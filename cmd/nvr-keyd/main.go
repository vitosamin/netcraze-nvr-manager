// Command nvr-keyd is the activation server for one-time installation keys
// of Netcraze NVR Manager.
//
// The server keeps SHA-256 hashes of keys, never the keys themselves. An
// activation request consumes a key once; repeated requests with the same key
// are rejected.
package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	maxKeyLength = 128
	maxBodyBytes = 4096
	rateLimit    = 30
	ratePeriod   = time.Minute
)

type keyRecord struct {
	ID     int    `json:"id"`
	SHA256 string `json:"sha256"`
	Used   bool   `json:"used"`
	UsedAt string `json:"used_at,omitempty"`
	UsedBy string `json:"used_by,omitempty"`
}

type keyStore struct {
	Version int         `json:"version"`
	Keys    []keyRecord `json:"keys"`
}

type activationServer struct {
	mu      sync.Mutex
	path    string
	store   keyStore
	limiter *rateLimiter
}

type rateLimiter struct {
	mu   sync.Mutex
	hits map[string]*rateWindow
}

type rateWindow struct {
	reset time.Time
	count int
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{hits: make(map[string]*rateWindow)}
}

func (rl *rateLimiter) allow(ip string, now time.Time) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	if len(rl.hits) > 4096 {
		for key, w := range rl.hits {
			if !now.Before(w.reset) {
				delete(rl.hits, key)
			}
		}
	}
	w, ok := rl.hits[ip]
	if !ok || !now.Before(w.reset) {
		rl.hits[ip] = &rateWindow{reset: now.Add(ratePeriod), count: 1}
		return true
	}
	if w.count >= rateLimit {
		return false
	}
	w.count++
	return true
}

func normalizeKey(input string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(input) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			if b.Len() >= maxKeyLength {
				break
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

func hashKey(input string) string {
	sum := sha256.Sum256([]byte(normalizeKey(input)))
	return hex.EncodeToString(sum[:])
}

func loadStore(path string) (keyStore, error) {
	var store keyStore
	data, err := os.ReadFile(path)
	if err != nil {
		return store, err
	}
	if err := json.Unmarshal(data, &store); err != nil {
		return store, fmt.Errorf("разбор %s: %w", path, err)
	}
	if store.Version == 0 {
		store.Version = 1
	}
	seenIDs := make(map[int]bool, len(store.Keys))
	seenHashes := make(map[string]bool, len(store.Keys))
	for i := range store.Keys {
		k := &store.Keys[i]
		k.SHA256 = strings.ToLower(strings.TrimSpace(k.SHA256))
		if k.ID <= 0 {
			return store, fmt.Errorf("ключ #%d: некорректный id", i+1)
		}
		if len(k.SHA256) != sha256.Size*2 {
			return store, fmt.Errorf("ключ #%d: некорректный sha256", k.ID)
		}
		if _, err := hex.DecodeString(k.SHA256); err != nil {
			return store, fmt.Errorf("ключ #%d: некорректный sha256", k.ID)
		}
		if seenIDs[k.ID] {
			return store, fmt.Errorf("дублирующийся id ключа: %d", k.ID)
		}
		if seenHashes[k.SHA256] {
			return store, fmt.Errorf("дублирующийся хеш ключа: %d", k.ID)
		}
		seenIDs[k.ID] = true
		seenHashes[k.SHA256] = true
	}
	return store, nil
}

func (s *activationServer) saveLocked() error {
	data, err := json.MarshalIndent(s.store, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	dir := "."
	if i := strings.LastIndex(s.path, "/"); i >= 0 {
		dir = s.path[:i]
	}
	tmp, err := os.CreateTemp(dir, ".nvr-keys-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if net.ParseIP(first) != nil {
			return first
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func (s *activationServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	switch path {
	case "/healthz", "/nvr-key/healthz":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "/activate", "/nvr-key/activate":
		s.handleActivate(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "not_found"})
	}
}

func (s *activationServer) handleActivate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "method_not_allowed"})
		return
	}
	ip := clientIP(r)
	now := time.Now()
	if !s.limiter.allow(ip, now) {
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"ok": false, "error": "rate_limited"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var req struct {
		Key     string `json:"key"`
		Install string `json:"install_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_request"})
		return
	}
	key := normalizeKey(req.Key)
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "bad_request"})
		return
	}
	digest := hashKey(key)

	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i := range s.store.Keys {
		if subtle.ConstantTimeCompare([]byte(s.store.Keys[i].SHA256), []byte(digest)) == 1 {
			idx = i
			break
		}
	}
	if idx < 0 {
		log.Printf("activation: неизвестный ключ (sha256 %.12s) от %s", digest, ip)
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "unknown_key"})
		return
	}
	record := &s.store.Keys[idx]
	if record.Used {
		log.Printf("activation: ключ %d уже использован, повтор от %s", record.ID, ip)
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "already_used", "id": record.ID})
		return
	}
	record.Used = true
	record.UsedAt = now.UTC().Format(time.RFC3339)
	record.UsedBy = strings.TrimSpace(req.Install)
	if len(record.UsedBy) > 120 {
		record.UsedBy = record.UsedBy[:120]
	}
	if err := s.saveLocked(); err != nil {
		record.Used = false
		record.UsedAt = ""
		record.UsedBy = ""
		log.Printf("activation: не удалось сохранить ключ %d: %v", record.ID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "storage_error"})
		return
	}
	log.Printf("activation: ключ %d использован, установка от %s", record.ID, ip)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": record.ID, "used_at": record.UsedAt})
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8104", "адрес прослушивания")
	storePath := flag.String("store", "", "путь к JSON-файлу с ключами")
	flag.Parse()
	if *storePath == "" {
		fmt.Fprintln(os.Stderr, "нужен -store PATH")
		os.Exit(2)
	}
	store, err := loadStore(*storePath)
	if err != nil {
		log.Fatalf("не удалось загрузить ключи: %v", err)
	}
	used := 0
	for _, k := range store.Keys {
		if k.Used {
			used++
		}
	}
	srv := &activationServer{path: *storePath, store: store, limiter: newRateLimiter()}
	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()
	log.Printf("nvr-keyd слушает %s, ключей: %d, использовано: %d", *listen, len(store.Keys), used)
	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("сервер остановлен: %v", err)
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testServer(t *testing.T, keys ...string) (*activationServer, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "keys.json")
	store := keyStore{Version: 1}
	for i, key := range keys {
		store.Keys = append(store.Keys, keyRecord{ID: i + 1, SHA256: hashKey(key)})
	}
	data, err := json.Marshal(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	return &activationServer{path: path, store: loaded, limiter: newRateLimiter()}, path
}

func activate(t *testing.T, srv *activationServer, body string, remote string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/nvr-key/activate", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestActivateConsumesKeyOnce(t *testing.T) {
	srv, path := testServer(t, "NVR-AAAA-BBBB-CCCC-DDDD-EEEE")
	rec := activate(t, srv, `{"key":"NVR-AAAA-BBBB-CCCC-DDDD-EEEE"}`, "203.0.113.10:5000")
	if rec.Code != http.StatusOK {
		t.Fatalf("первый запрос: код %d, тело %s", rec.Code, rec.Body.String())
	}
	rec = activate(t, srv, `{"key":"NVR-AAAA-BBBB-CCCC-DDDD-EEEE"}`, "203.0.113.11:5000")
	if rec.Code != http.StatusConflict {
		t.Fatalf("повторный запрос: код %d, тело %s", rec.Code, rec.Body.String())
	}
	reloaded, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reloaded.Keys[0].Used || reloaded.Keys[0].UsedAt == "" {
		t.Fatalf("ключ не отмечен использованным: %+v", reloaded.Keys[0])
	}
}

func TestActivateNormalizationAndErrors(t *testing.T) {
	srv, _ := testServer(t, "NVR-AAAA-BBBB-CCCC-DDDD-EEEE")
	rec := activate(t, srv, `{"key":"nvr aaaa bbbb cccc dddd eeee"}`, "203.0.113.20:5000")
	if rec.Code != http.StatusOK {
		t.Fatalf("ключ с нижним регистром и пробелами: код %d", rec.Code)
	}
	srv2, _ := testServer(t, "NVR-AAAA-BBBB-CCCC-DDDD-EEEE")
	if rec := activate(t, srv2, `{"key":"NVR-WRONG"}`, "203.0.113.21:5000"); rec.Code != http.StatusNotFound {
		t.Fatalf("неизвестный ключ: код %d", rec.Code)
	}
	if rec := activate(t, srv2, `not json`, "203.0.113.22:5000"); rec.Code != http.StatusBadRequest {
		t.Fatalf("плохой JSON: код %d", rec.Code)
	}
	if rec := activate(t, srv2, `{"key":""}`, "203.0.113.23:5000"); rec.Code != http.StatusBadRequest {
		t.Fatalf("пустой ключ: код %d", rec.Code)
	}
}

func TestRateLimitAndHealth(t *testing.T) {
	srv, _ := testServer(t, "NVR-AAAA-BBBB-CCCC-DDDD-EEEE")
	now := time.Now()
	for i := 0; i < rateLimit; i++ {
		if !srv.limiter.allow("203.0.113.30", now) {
			t.Fatalf("запрос %d отклонён слишком рано", i+1)
		}
	}
	if srv.limiter.allow("203.0.113.30", now) {
		t.Fatal("превышение лимита не отловлено")
	}
	if rec := activate(t, srv, `{"key":"NVR-AAAA-BBBB-CCCC-DDDD-EEEE"}`, "203.0.113.40:5000"); rec.Code != http.StatusOK {
		t.Fatalf("после лимита другого IP: код %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz: код %d", rec.Code)
	}
}

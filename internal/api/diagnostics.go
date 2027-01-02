package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/events"
	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
)

const (
	diagnosticsKind          = "netcraze-nvr-diagnostics"
	diagnosticsVersion       = 1
	diagnosticsLogTailBytes  = 1 << 20
	diagnosticsEventsLimit   = 500
	diagnosticsEventLookback = 24 * time.Hour
)

type diagnosticsManifest struct {
	Kind        string    `json:"kind"`
	Version     int       `json:"version"`
	GeneratedAt time.Time `json:"generated_at"`
	AppVersion  string    `json:"app_version"`
	Commit      string    `json:"commit,omitempty"`
	BuildDate   string    `json:"build_date,omitempty"`
	Files       []string  `json:"files"`
}

type diagnosticsEnvironment struct {
	AppVersion     string    `json:"app_version"`
	Commit         string    `json:"commit,omitempty"`
	BuildDate      string    `json:"build_date,omitempty"`
	GoVersion      string    `json:"go_version"`
	GOOS           string    `json:"goos"`
	GOARCH         string    `json:"goarch"`
	NumCPU         int       `json:"num_cpu"`
	GOMAXPROCS     int       `json:"gomaxprocs"`
	Goroutines     int       `json:"goroutines"`
	HeapAllocBytes uint64    `json:"heap_alloc_bytes"`
	HeapSysBytes   uint64    `json:"heap_sys_bytes"`
	SysBytes       uint64    `json:"sys_bytes"`
	Hostname       string    `json:"hostname"`
	StartedAt      time.Time `json:"started_at"`
	CollectedAt    time.Time `json:"collected_at"`
	UptimeSeconds  float64   `json:"uptime_seconds"`
	ConfigDir      string    `json:"config_dir"`
	StateDir       string    `json:"state_dir"`
	RuntimeDir     string    `json:"runtime_dir"`
}

func (s *Server) handleSystemDiagnostics(w http.ResponseWriter, r *http.Request) {
	user := requestUser(r)
	blob, filename, err := s.buildDiagnostics()
	if err != nil {
		s.app.Logger.Warn("не удалось собрать диагностический пакет: %v", err)
		writeAPIError(w, http.StatusInternalServerError, "diagnostics_failed", "не удалось собрать диагностический пакет")
		return
	}
	s.app.Logger.Info("пользователь %s скачал диагностический пакет", user.Username)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(blob)
}

// buildDiagnostics collects a support bundle without credentials. Camera URLs
// go through the same masking as the API, and raw logs are passed through
// logx.Redact once more. Keys, encrypted camera data, password hashes and
// configuration directories are never copied into the archive.
func (s *Server) buildDiagnostics() ([]byte, string, error) {
	now := time.Now()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := make([]string, 0, 12)

	add := func(name string, data []byte) error {
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now}
		hdr.SetMode(0o600)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
		files = append(files, name)
		return nil
	}
	addJSON := func(name string, v any) error {
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		return add(name, append(data, '\n'))
	}

	readme := fmt.Sprintf(`Диагностический пакет Netcraze NVR Manager

Собран: %s
Версия: %s
Коммит: %s
Дата сборки: %s

Отправьте этот ZIP-файл целиком разработчику. Пароли и ключи в пакет не
включены: URL камер замаскированы, журналы прошли очистку секретов.

Состав:
- manifest.json: сведения о пакете
- system.json: состояние NVR, ресурсы, хранилище, live и запись
- cameras.json: камеры и их состояние
- config.json: настройки приложения
- events.json: события за последние 24 часа
- environment.json: версия Go, ОС, память процесса
- logs/app.log, app.log.1, console.log: журналы

В пакет намеренно не входят: master.key, cameras.enc, users.json,
начальные пароли, ключи установки и резервные копии.
`, now.Format(time.RFC3339), s.app.Version, s.app.Commit, s.app.BuildDate)
	if err := add("README.txt", []byte(readme)); err != nil {
		return nil, "", err
	}
	if err := addJSON("system.json", s.systemStatus()); err != nil {
		return nil, "", err
	}
	if err := addJSON("cameras.json", map[string]any{"cameras": s.cameraViews()}); err != nil {
		return nil, "", err
	}
	if err := addJSON("config.json", s.app.Config()); err != nil {
		return nil, "", err
	}

	from := now.Add(-diagnosticsEventLookback)
	evs := s.app.Events.Query(events.Filter{From: from, To: now, Limit: diagnosticsEventsLimit})
	if err := addJSON("events.json", map[string]any{"events": evs, "from": from, "to": now}); err != nil {
		return nil, "", err
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	hostname, _ := os.Hostname()
	env := diagnosticsEnvironment{
		AppVersion: s.app.Version, Commit: s.app.Commit, BuildDate: s.app.BuildDate,
		GoVersion: runtime.Version(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
		NumCPU: runtime.NumCPU(), GOMAXPROCS: runtime.GOMAXPROCS(0), Goroutines: runtime.NumGoroutine(),
		HeapAllocBytes: ms.HeapAlloc, HeapSysBytes: ms.HeapSys, SysBytes: ms.Sys,
		Hostname: hostname, StartedAt: s.startedAt, CollectedAt: now,
		UptimeSeconds: now.Sub(s.startedAt).Seconds(),
		ConfigDir:     s.app.ConfigDir, StateDir: s.app.StateDir, RuntimeDir: s.app.RuntimeDir,
	}
	if err := addJSON("environment.json", env); err != nil {
		return nil, "", err
	}

	logs := []struct {
		name  string
		path  string
		limit int64
	}{
		{"logs/app.log", filepath.Join(s.app.StateDir, "app.log"), diagnosticsLogTailBytes},
		{"logs/app.log.1", filepath.Join(s.app.StateDir, "app.log.1"), diagnosticsLogTailBytes},
		{"logs/console.log", filepath.Join(s.app.StateDir, "console.log"), diagnosticsLogTailBytes},
	}
	for _, lf := range logs {
		data, ok, err := readDiagnosticLog(lf.path, lf.limit)
		if err != nil {
			return nil, "", fmt.Errorf("журнал %s: %w", lf.name, err)
		}
		if !ok {
			continue
		}
		if err := add(lf.name, data); err != nil {
			return nil, "", err
		}
	}

	manifest := diagnosticsManifest{
		Kind: diagnosticsKind, Version: diagnosticsVersion, GeneratedAt: now,
		AppVersion: s.app.Version, Commit: s.app.Commit, BuildDate: s.app.BuildDate,
		Files: append(append([]string(nil), files...), "manifest.json"),
	}
	if err := addJSON("manifest.json", manifest); err != nil {
		return nil, "", err
	}
	if err := zw.Close(); err != nil {
		return nil, "", err
	}
	filename := "netcraze-nvr-diagnostics-" + now.Format("20060102-150405") + ".zip"
	return buf.Bytes(), filename, nil
}

func readDiagnosticLog(path string, maxBytes int64) ([]byte, bool, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	var data []byte
	if st.Size() > maxBytes {
		if _, err := f.Seek(st.Size()-maxBytes, io.SeekStart); err != nil {
			return nil, false, err
		}
		raw, err := io.ReadAll(f)
		if err != nil {
			return nil, false, err
		}
		// The tail starts in the middle of a line; drop that partial line.
		if idx := bytes.IndexByte(raw, '\n'); idx >= 0 {
			data = raw[idx+1:]
		}
	} else {
		data, err = io.ReadAll(f)
		if err != nil {
			return nil, false, err
		}
	}
	return []byte(logx.Redact(string(data))), true, nil
}

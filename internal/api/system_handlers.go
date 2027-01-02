package api

import (
	"context"
	"math"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/archive"
	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/storage"
	"github.com/vitosamin/netcraze-nvr-manager/internal/sysinfo"
)

func (s *Server) storageSnapshot() (storage.Status, archive.Stats, []storage.Candidate) {
	cfg := s.app.Config()
	_ = s.app.Archive.Sync(false)
	stats := s.app.Archive.Stats()
	st := s.app.Storage.Check(false)
	st.ArchiveUsed = stats.Bytes
	if st.Valid && st.MaxBytes > 0 {
		byMax := st.MaxBytes - stats.Bytes
		if byMax < 0 {
			byMax = 0
		}
		if st.UsableBytes > byMax {
			st.UsableBytes = byMax
		}
	}
	candidates, err := storage.Candidates(cfg.Storage.Root)
	if err != nil {
		candidates = []storage.Candidate{}
	}
	if candidates == nil {
		candidates = []storage.Candidate{}
	}
	return st, stats, candidates
}

func (s *Server) handleStorageGet(w http.ResponseWriter, r *http.Request) {
	cfg := s.app.Config()
	st, stats, candidates := s.storageSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"storage": st, "candidates": candidates, "archive": stats,
		"config": cfg.Storage, "version": s.app.Version,
	})
}

type storageUpdateInput struct {
	Root         *string `json:"root"`
	MinFreeBytes *int64  `json:"min_free_bytes"`
	MaxBytes     *int64  `json:"max_bytes"`
	Initialize   bool    `json:"initialize"`
}

func (s *Server) handleStoragePut(w http.ResponseWriter, r *http.Request) {
	var in storageUpdateInput
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	cfg := s.app.Config()
	oldRoot := cfg.Storage.Root
	newRoot := oldRoot
	if in.Root != nil {
		newRoot = strings.TrimSpace(*in.Root)
	}
	if newRoot != oldRoot {
		if newRoot == "" {
			// Explicitly unconfiguring storage is allowed and stops recording.
		} else if !in.Initialize {
			writeAPIError(w, http.StatusBadRequest, "initialize_required", "смена хранилища требует подтверждения инициализации (initialize=true)")
			return
		}
	}
	if in.Initialize && newRoot != "" {
		if err := storage.Initialize(newRoot); err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", publicError(err))
			return
		}
	}
	if newRoot != "" && newRoot != oldRoot {
		// Validate the marker before persisting. SkipValidation is never used
		// in production, so this rejects system storage and unprepared mounts.
		probe := storage.New(storage.Options{Root: newRoot, MinFreeBytes: cfg.Storage.MinFreeBytes, MaxBytes: cfg.Storage.MaxBytes})
		if st := probe.Check(true); !st.Valid {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "хранилище не прошло проверку: "+st.Message)
			return
		}
	}
	if in.MinFreeBytes != nil {
		cfg.Storage.MinFreeBytes = *in.MinFreeBytes
	}
	if in.MaxBytes != nil {
		cfg.Storage.MaxBytes = *in.MaxBytes
	}
	cfg.Storage.Root = newRoot
	if err := cfg.Validate(); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if _, err := s.app.SaveConfig(cfg); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", publicError(err))
		return
	}
	user := requestUser(r)
	if newRoot == "" {
		s.app.Logger.Warn("хранилище отключено пользователем %s; запись остановлена", user.Username)
	} else if newRoot != oldRoot {
		s.app.Logger.Info("хранилище изменено пользователем %s: %s", user.Username, newRoot)
	} else {
		s.app.Logger.Info("параметры хранилища изменены пользователем %s", user.Username)
	}
	st, stats, candidates := s.storageSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"storage": st, "candidates": candidates, "archive": stats, "config": s.app.Config().Storage,
	})
}

type estimatesView struct {
	MaxCameras         int     `json:"max_cameras"`
	TargetMaxCameras   int     `json:"target_max_cameras"`
	CPUCores           int     `json:"cpu_cores"`
	CPUFactor          int     `json:"cpu_factor"`
	MemoryCapCameras   int     `json:"memory_cap_cameras"`
	MemoryPerCameraMiB int64   `json:"memory_per_camera_mib"`
	ArchiveBudgetBytes int64   `json:"archive_budget_bytes"`
	CurrentBytesPerDay float64 `json:"current_bytes_per_day"`
	CapacityDays       float64 `json:"capacity_days"`
	RemainingDays      float64 `json:"remaining_days"`
	MaxRetentionDays   int     `json:"max_retention_days"`
	BitrateEstimated   bool    `json:"bitrate_estimated"`
	MeasuredWriteBps   uint64  `json:"measured_write_bps"`
	Basis              string  `json:"basis"`
}

const fallbackCameraBitrate = 4_000_000

func (s *Server) estimates() estimatesView {
	cfg := s.app.Config()
	cams := s.app.Cameras()
	latest := s.app.Monitor.Latest()
	st := s.app.Storage.Check(false)
	stats := s.app.Archive.Stats()
	out := estimatesView{
		TargetMaxCameras:   cfg.Monitor.TargetMaxCameras,
		MeasuredWriteBps:   latest.RecorderBps,
		MemoryPerCameraMiB: 48,
		Basis:              "оценка: 3 виртуальные камеры на ядро CPU, 48 МиБ RAM на камеру, резерв ОС 25% (не менее 128 МиБ)",
	}
	out.CPUCores = sysinfo.NumCPU()
	out.CPUFactor = out.CPUCores * 3
	var reserve uint64
	if latest.MemTotalBytes > 0 {
		reserve = latest.MemTotalBytes / 4
		if reserve < 128<<20 {
			reserve = 128 << 20
		}
	}
	if reserve < latest.MemTotalBytes {
		out.MemoryCapCameras = int((latest.MemTotalBytes - reserve) / (48 << 20))
	}
	if out.MemoryCapCameras < 1 {
		out.MemoryCapCameras = 1
	}
	out.MaxCameras = out.TargetMaxCameras
	if out.CPUFactor < out.MaxCameras {
		out.MaxCameras = out.CPUFactor
	}
	if out.MemoryCapCameras < out.MaxCameras {
		out.MaxCameras = out.MemoryCapCameras
	}
	if out.MaxCameras < 1 {
		out.MaxCameras = 1
	}

	var totalBps int64
	fallbackBitrate := false
	maxRet := 0
	for _, cam := range cams {
		if cam.RetentionDays > maxRet {
			maxRet = cam.RetentionDays
		}
		if !cam.Enabled || cam.RecordMode == config.RecordOff {
			continue
		}
		br := int64(s.app.Runtime(cam.ID).Probe.Bitrate)
		if br <= 0 {
			br = fallbackCameraBitrate
			fallbackBitrate = true
		}
		totalBps += br
	}
	out.MaxRetentionDays = maxRet
	writeBps := float64(latest.RecorderBps)
	if writeBps <= 0 {
		writeBps = float64(totalBps)
		out.BitrateEstimated = fallbackBitrate
	}
	out.CurrentBytesPerDay = writeBps / 8 * 86400
	if st.Configured && st.Valid {
		budget := st.TotalBytes - cfg.Storage.MinFreeBytes
		if budget < 0 {
			budget = 0
		}
		if cfg.Storage.MaxBytes > 0 && cfg.Storage.MaxBytes < budget {
			budget = cfg.Storage.MaxBytes
		}
		out.ArchiveBudgetBytes = budget
		if out.CurrentBytesPerDay > 0 {
			out.CapacityDays = float64(budget) / out.CurrentBytesPerDay
			remaining := budget - stats.Bytes
			if remaining < 0 {
				remaining = 0
			}
			out.RemainingDays = float64(remaining) / out.CurrentBytesPerDay
		}
	}
	// Avoid NaN/Inf in JSON output.
	if math.IsNaN(out.CapacityDays) || math.IsInf(out.CapacityDays, 0) {
		out.CapacityDays = 0
	}
	if math.IsNaN(out.RemainingDays) || math.IsInf(out.RemainingDays, 0) {
		out.RemainingDays = 0
	}
	return out
}

func (s *Server) systemStatus() map[string]any {
	cfg := s.app.Config()
	latest := s.app.Monitor.Latest()
	st, stats, candidates := s.storageSnapshot()
	_ = candidates
	views := s.cameraViews()
	online, enabled, recording, reconnecting := 0, 0, 0, 0
	for _, v := range views {
		if v.Enabled {
			enabled++
		}
		if v.Online {
			online++
		}
		if v.Recorder != nil {
			if v.Recorder.State == "recording" {
				recording++
			}
			if v.Recorder.State == "reconnecting" || v.Recorder.State == "error" {
				reconnecting++
			}
		}
	}
	hostname, _ := os.Hostname()
	return map[string]any{
		"version": s.app.Version, "now": time.Now(), "started_at": s.startedAt,
		"guard": s.app.Monitor.Guard(), "hardware": latest, "history": s.app.Monitor.History(),
		"live": s.app.Live.Status(), "recorders": s.app.Recorder.Status(),
		"storage": st, "archive": stats, "estimates": s.estimates(),
		"summary": map[string]any{
			"cameras_total": len(views), "cameras_enabled": enabled, "cameras_online": online,
			"recording": recording, "reconnecting": reconnecting,
		},
		"system": map[string]any{
			"hostname": hostname, "os": runtime.GOOS, "arch": runtime.GOARCH,
			"go": runtime.Version(), "cpu_cores": sysinfo.NumCPU(),
			"commit": s.app.Commit, "build_date": s.app.BuildDate,
			"timezone": time.Local.String(), "config": map[string]any{
				"segment_seconds": cfg.Recording.SegmentSeconds,
				"probe_seconds":   cfg.Recording.ProbeSeconds,
			},
		},
	}
}

func (s *Server) handleSystemStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.systemStatus())
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	level := r.URL.Query().Get("level")
	switch strings.ToUpper(level) {
	case "INFO", "WARN", "ERROR":
	default:
		level = "INFO"
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 200
	}
	if limit > 500 {
		limit = 500
	}
	entries := s.app.Logger.Entries(level, limit)
	if entries == nil {
		entries = nil
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"entries": entries, "level": level, "log_file": "app.log",
	})
}

func binaryVersion(ctx context.Context, path string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, path, args...).Output()
	if err != nil {
		return "", err
	}
	line := strings.Split(strings.TrimSpace(string(out)), "\n")[0]
	if len(line) > 160 {
		line = line[:160]
	}
	return line, nil
}

func (s *Server) handleUpdates(w http.ResponseWriter, r *http.Request) {
	cfg := s.app.Config()
	components := []map[string]any{}
	for _, c := range []struct {
		name string
		path string
		args []string
	}{
		{"ffmpeg", cfg.Recording.FFmpeg, []string{"-version"}},
		{"ffprobe", cfg.Recording.FFprobe, []string{"-version"}},
	} {
		item := map[string]any{"name": c.name, "path": c.path}
		if version, err := binaryVersion(r.Context(), c.path, c.args...); err == nil {
			item["available"] = true
			item["version"] = version
		} else {
			item["available"] = false
			item["error"] = publicError(err)
		}
		components = append(components, item)
	}
	goPath, _ := exec.LookPath(cfg.Live.Go2rtc)
	goItem := map[string]any{
		"name": "go2rtc", "path": cfg.Live.Go2rtc,
		"available": goPath != "",
	}
	if goPath != "" {
		if version, err := binaryVersion(r.Context(), goPath, "-v"); err == nil {
			goItem["version"] = version
		} else {
			goItem["version"] = "go2rtc доступен"
		}
	} else {
		goItem["error"] = "исполняемый файл не найден"
	}
	components = append(components, goItem)
	writeJSON(w, http.StatusOK, map[string]any{
		"version": s.app.Version, "components": components,
		"mode": "offline",
		"update": map[string]any{
			"summary": "Автономное обновление выполняется установщиком из локального пакета; веб-интерфейс не запускает команды и не скачивает файлы из интернета.",
			"steps": []string{
				"Скачайте релиз Netcraze NVR Manager для нужной архитектуры на компьютер администратора.",
				"Скопируйте архив на роутер и запустите install.sh update --package <файл>.",
				"Установщик проверит SHA-256 и совместимость, сохранит конфигурацию и архив, переключит версию.",
				"При проблеме вернитесь предыдущей версией: install.sh rollback.",
			},
			"rollback": "install.sh rollback",
		},
	})
}

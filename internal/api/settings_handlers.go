package api

import (
	"net/http"

	"encoding/base64"
	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/secret"
)

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.app.Config(), "version": s.app.Version, "started_at": s.startedAt,
	})
}

func (s *Server) handleSettingsPut(w http.ResponseWriter, r *http.Request) {
	var cfg config.Config
	if err := decodeJSON(w, r, &cfg, 128<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	old := s.app.Config()
	// Executable paths and the storage root are deliberately not editable via
	// the web API: paths can start processes, and storage has its own safety
	// validation endpoint.
	cfg.Recording.FFmpeg = old.Recording.FFmpeg
	cfg.Recording.FFprobe = old.Recording.FFprobe
	cfg.Live.Go2rtc = old.Live.Go2rtc
	cfg.Storage = old.Storage
	restart, err := s.app.SaveConfig(cfg)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", publicError(err))
		return
	}
	user := requestUser(r)
	s.app.Logger.Info("настройки изменены пользователем %s (требуется перезапуск: %v)", user.Username, restart)
	writeJSON(w, http.StatusOK, map[string]any{
		"config": s.app.Config(), "restart_required": restart,
	})
}

type backupRequest struct {
	Passphrase string `json:"passphrase"`
}

func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	var req backupRequest
	if err := decodeJSON(w, r, &req, 16<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if len(req.Passphrase) < 8 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "парольная фраза должна быть не короче 8 символов")
		return
	}
	blob, err := s.app.ExportBackup(req.Passphrase)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", publicError(err))
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="netcraze-nvr-backup.nvrbackup"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(blob)
}

type restoreRequest struct {
	Passphrase string `json:"passphrase"`
	Data       string `json:"data"` // base64 of the .nvrbackup file
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	var req restoreRequest
	if err := decodeJSON(w, r, &req, 8<<20); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if len(req.Passphrase) < 8 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "парольная фраза должна быть не короче 8 символов")
		return
	}
	blob, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil || len(blob) == 0 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "файл резервной копии повреждён")
		return
	}
	if err := s.app.RestoreBackup(req.Passphrase, blob); err != nil {
		status := http.StatusBadRequest
		if err == secret.ErrWrongPassphrase {
			status = http.StatusForbidden
		}
		writeAPIError(w, status, "restore_failed", publicError(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "restart_required": true,
		"message": "конфигурация восстановлена; перезапустите службу, после чего войдите снова",
	})
}

package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/archive"
	"github.com/vitosamin/netcraze-nvr-manager/internal/events"
	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
)

func parseTimeParam(v string) (time.Time, error) {
	if strings.TrimSpace(v) == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("время должно быть в формате RFC3339, например 2026-12-29T10:00:00+02:00")
}

func (s *Server) handleArchiveList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, err := parseTimeParam(q.Get("from"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	to, err := parseTimeParam(q.Get("to"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	now := time.Now()
	if to.IsZero() {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-24 * time.Hour)
	}
	if !from.Before(to) {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "начало интервала должно быть раньше конца")
		return
	}
	if to.Sub(from) > 32*24*time.Hour {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "интервал архива не должен превышать 32 дня")
		return
	}
	cameraID := q.Get("camera")
	if len(cameraID) > 64 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "некорректный id камеры")
		return
	}
	if err := s.app.Archive.Sync(false); err != nil {
		s.app.Logger.Warn("архив: обновление индекса: %v", err)
	}
	segs, truncated := s.app.Archive.Query(archive.Query{CameraID: cameraID, From: from, To: to, Limit: 5000})
	if segs == nil {
		segs = []archive.Segment{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"segments": segs, "truncated": truncated, "from": from, "to": to, "now": now,
	})
}

func (s *Server) serveSegment(w http.ResponseWriter, r *http.Request, seg archive.Segment, attachment bool) {
	f, fi, err := s.app.Archive.Open(seg)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", "файл сегмента не найден")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, no-store")
	if attachment {
		w.Header().Set("Content-Disposition", `attachment; filename="nvr-`+seg.Start.UTC().Format("20060102-150405")+`.mp4"`)
	} else {
		w.Header().Set("Content-Disposition", `inline; filename="nvr-`+seg.Start.UTC().Format("20060102-150405")+`.mp4"`)
	}
	http.ServeContent(w, r, "segment.mp4", fi.ModTime(), f)
}

func (s *Server) segmentFromRequest(w http.ResponseWriter, r *http.Request) (archive.Segment, bool) {
	id := r.PathValue("id")
	if len(id) > 80 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "некорректный id сегмента")
		return archive.Segment{}, false
	}
	if err := s.app.Archive.Sync(false); err != nil {
		s.app.Logger.Warn("архив: обновление индекса: %v", err)
	}
	seg, err := s.app.Archive.Get(id)
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "not_found", "сегмент не найден")
		return archive.Segment{}, false
	}
	return seg, true
}

func (s *Server) handleSegmentPlay(w http.ResponseWriter, r *http.Request) {
	seg, ok := s.segmentFromRequest(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("transcode") == "1" {
		s.transcodeSegment(w, r, seg)
		return
	}
	s.serveSegment(w, r, seg, false)
}

func (s *Server) handleSegmentDownload(w http.ResponseWriter, r *http.Request) {
	seg, ok := s.segmentFromRequest(w, r)
	if !ok {
		return
	}
	s.serveSegment(w, r, seg, true)
}

// transcodeSegment is an explicit, rate-limited fallback for browsers that
// cannot decode H.265. Video is always recorded with stream copy (audio is
// converted to AAC); only
// this on-demand playback path may use libx264.
func (s *Server) transcodeSegment(w http.ResponseWriter, r *http.Request, seg archive.Segment) {
	if s.app.Monitor.Guard() {
		writeAPIError(w, http.StatusServiceUnavailable, "guard", "защита ресурсов активна: транскодирование временно недоступно")
		return
	}
	select {
	case s.transcodeSem <- struct{}{}:
		defer func() { <-s.transcodeSem }()
	default:
		writeAPIError(w, http.StatusTooManyRequests, "busy", "другой сегмент уже транскодируется, повторите позже")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	cfg := s.app.Config()
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin", "-i", segmentFilePath(s, seg),
		"-map", "0:v:0?", "-map", "0:a:0?",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "23", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "128k",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1",
	}
	cmd := exec.CommandContext(ctx, cfg.Recording.FFmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		writeInternalError(w, s.app.Logger, err)
		return
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		writeAPIError(w, http.StatusBadGateway, "transcode_failed", "не удалось запустить ffmpeg: "+publicError(err))
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", `inline; filename="nvr-transcoded.mp4"`)
	_, copyErr := io.Copy(w, stdout)
	waitErr := cmd.Wait()
	if waitErr != nil && r.Context().Err() == nil {
		s.app.Logger.Warn("транскодирование сегмента %s: %s", seg.ID, logx.Redact(strings.TrimSpace(stderr.String())))
	}
	_ = copyErr
}

// segmentFilePath is isolated so the archive package remains the only place
// that knows internal file paths.
func segmentFilePath(s *Server, seg archive.Segment) string {
	return s.app.Archive.PathForFFmpeg(seg)
}

type exportRequest struct {
	IDs      []string `json:"ids"`
	CameraID string   `json:"camera_id"`
	From     string   `json:"from"`
	To       string   `json:"to"`
}

func (s *Server) handleArchiveExport(w http.ResponseWriter, r *http.Request) {
	var req exportRequest
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	ids := req.IDs
	if len(ids) == 0 && req.CameraID != "" {
		from, err := parseTimeParam(req.From)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		to, err := parseTimeParam(req.To)
		if err != nil {
			writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		if from.IsZero() || to.IsZero() || !from.Before(to) {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "для экспорта по времени нужны from и to")
			return
		}
		if to.Sub(from) > 12*time.Hour {
			writeAPIError(w, http.StatusBadRequest, "bad_request", "экспорт по времени ограничен 12 часами")
			return
		}
		segs, _ := s.app.Archive.Query(archive.Query{CameraID: req.CameraID, From: from, To: to})
		for _, seg := range segs {
			if !seg.Ongoing {
				ids = append(ids, seg.ID)
			}
		}
	}
	if len(ids) == 0 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "не выбраны фрагменты для экспорта")
		return
	}
	if len(ids) > 2000 {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "слишком много фрагментов (максимум 2000)")
		return
	}
	segs, err := s.app.Archive.ResolveForExport(ids)
	if err != nil {
		if errors.Is(err, archive.ErrOngoing) {
			writeAPIError(w, http.StatusConflict, "ongoing", "в выборку попал ещё записываемый сегмент; исключите последний фрагмент")
			return
		}
		writeAPIError(w, http.StatusNotFound, "not_found", publicError(err))
		return
	}
	var total time.Duration
	for _, seg := range segs {
		if !seg.End.IsZero() {
			total += seg.End.Sub(seg.Start)
		}
	}
	if total > 12*time.Hour {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "экспорт ограничен 12 часами записи")
		return
	}
	// Verify files before sending headers so a missing file yields a clean 404.
	for _, seg := range segs {
		f, _, err := s.app.Archive.Open(seg)
		if err != nil {
			writeAPIError(w, http.StatusNotFound, "not_found", "файл сегмента не найден")
			return
		}
		_ = f.Close()
	}
	if len(segs) == 1 {
		s.serveSegment(w, r, segs[0], true)
		return
	}
	select {
	case s.exportSem <- struct{}{}:
		defer func() { <-s.exportSem }()
	default:
		writeAPIError(w, http.StatusTooManyRequests, "busy", "другой экспорт уже выполняется, повторите позже")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Content-Disposition", `attachment; filename="nvr-export-`+time.Now().Format("20060102-150405")+`.mp4"`)
	w.Header().Set("Cache-Control", "no-store")
	cfg := s.app.Config()
	if err := s.app.Archive.ExportConcat(r.Context(), cfg.Recording.FFmpeg, segs, w); err != nil {
		s.app.Logger.Warn("экспорт архива: %v", err)
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, err := parseTimeParam(q.Get("from"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	to, err := parseTimeParam(q.Get("to"))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	now := time.Now()
	if to.IsZero() {
		to = now
	}
	if from.IsZero() {
		from = to.Add(-24 * time.Hour)
	}
	if !from.Before(to) {
		writeAPIError(w, http.StatusBadRequest, "bad_request", "начало интервала должно быть раньше конца")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	evs := s.app.Events.Query(events.Filter{
		CameraID: q.Get("camera"), Type: q.Get("type"), From: from, To: to, Limit: limit,
	})
	type eventView struct {
		events.Event
		Active bool `json:"active"`
	}
	out := make([]eventView, 0, len(evs))
	for _, e := range evs {
		out = append(out, eventView{Event: e, Active: e.Active()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": out, "from": from, "to": to})
}

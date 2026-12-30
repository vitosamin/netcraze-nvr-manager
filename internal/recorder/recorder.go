// Package recorder supervises one FFmpeg process per recording camera. Video
// is never transcoded: it is stream-copied into fragmented MP4 segments, which
// stay playable after a sudden power loss. Audio is converted to AAC because
// IP cameras often send G.711/PCM that MP4 cannot store.
package recorder

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
	"github.com/vitosamin/netcraze-nvr-manager/internal/storage"
)

const (
	StateStorageNotConfigured = "storage_not_configured"
	StateStorageMissing       = "storage_missing"
	StateStorageLow           = "storage_low"
	StateWaitingSchedule      = "waiting_schedule"
	StateStarting             = "starting"
	StateRecording            = "recording"
	StateReconnecting         = "reconnecting"
	StateError                = "error"
)

type Status struct {
	CameraID      string    `json:"camera_id"`
	State         string    `json:"state"`
	Message       string    `json:"message,omitempty"`
	PID           int       `json:"pid,omitempty"`
	Restarts      int       `json:"restarts"`
	LastError     string    `json:"last_error,omitempty"`
	LastSegmentAt time.Time `json:"last_segment_at,omitempty"`
	StartedAt     time.Time `json:"started_at,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type Process struct {
	CameraID string
	PID      int
}

type Manager struct {
	mu      sync.Mutex
	cfg     config.RecordingConfig
	storage *storage.Manager
	log     *logx.Logger
	runners map[string]*runner
	ctx     context.Context
	cancel  context.CancelFunc
	started bool
}

func New(cfg config.RecordingConfig, st *storage.Manager, log *logx.Logger) *Manager {
	return &Manager{cfg: cfg, storage: st, log: log, runners: map[string]*runner{}}
}

func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.started {
		return
	}
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.started = true
}

func (m *Manager) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	m.started = false
	m.cancel = nil
	old := make([]*runner, 0, len(m.runners))
	for _, r := range m.runners {
		old = append(old, r)
	}
	m.runners = map[string]*runner{}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	waitRunners(old, 7*time.Second)
}

func waitRunners(rs []*runner, timeout time.Duration) {
	if len(rs) == 0 {
		return
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for _, r := range rs {
		select {
		case <-r.done:
		case <-deadline.C:
			return
		}
	}
}

type desired struct {
	cam config.Camera
	sig string
}

// Apply reconciles running supervisors with the desired camera list. Unchanged
// cameras are not interrupted; changed ones are stopped and started again.
func (m *Manager) Apply(cams []config.Camera, cfg config.RecordingConfig) {
	m.mu.Lock()
	if !m.started {
		m.mu.Unlock()
		return
	}
	m.cfg = cfg
	ctx := m.ctx
	want := map[string]desired{}
	for _, cam := range cams {
		if !cam.Enabled || cam.RecordMode == config.RecordOff {
			continue
		}
		want[cam.ID] = desired{cam: config.CloneCamera(cam), sig: m.signature(cam, cfg)}
	}
	var stop []*runner
	next := make(map[string]*runner, len(m.runners))
	for id, r := range m.runners {
		w, ok := want[id]
		if ok && w.sig == r.sig {
			next[id] = r
			delete(want, id)
			continue
		}
		stop = append(stop, r)
	}
	m.runners = next
	m.mu.Unlock()

	// Cancel all obsolete supervisors first so their FFmpeg processes stop in
	// parallel, then wait before starting replacements for the same camera.
	for _, r := range stop {
		r.cancel()
	}
	waitRunners(stop, 7*time.Second)

	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started || ctx.Err() != nil {
		return
	}
	for id, d := range want {
		rctx, rcancel := context.WithCancel(ctx)
		r := newRunner(rctx, rcancel, d.cam, d.sig, m.cfg, m.storage, m.log)
		m.runners[id] = r
		go r.run()
	}
}

func (m *Manager) signature(cam config.Camera, cfg config.RecordingConfig) string {
	type sigCam struct {
		ID            string
		SourceURL     string
		RecordMode    string
		Schedule      []config.ScheduleWindow
		SegmentSec    int
		FFmpeg        string
		StaleSegments int
		MaxBackoff    int
		StorageRev    uint64
	}
	c := sigCam{
		ID: cam.ID, SourceURL: cam.MainURL, RecordMode: cam.RecordMode, Schedule: cam.Schedule,
		SegmentSec: cfg.SegmentSeconds, FFmpeg: cfg.FFmpeg, StaleSegments: cfg.StaleSegments,
		MaxBackoff: cfg.MaxBackoffSeconds, StorageRev: m.storage.Revision(),
	}
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:16])
}

func (m *Manager) Status() []Status {
	m.mu.Lock()
	rs := make([]*runner, 0, len(m.runners))
	for _, r := range m.runners {
		rs = append(rs, r)
	}
	m.mu.Unlock()
	out := make([]Status, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.currentStatus())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CameraID < out[j].CameraID })
	return out
}

func (m *Manager) Processes() []Process {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Process, 0, len(m.runners))
	for id, r := range m.runners {
		if pid := r.pid(); pid > 0 {
			out = append(out, Process{CameraID: id, PID: pid})
		}
	}
	return out
}

type runner struct {
	ctx    context.Context
	cancel context.CancelFunc
	cam    config.Camera
	sig    string
	cfg    config.RecordingConfig
	st     *storage.Manager
	log    *logx.Logger
	done   chan struct{}

	mu            sync.Mutex
	status        Status
	cmd           *exec.Cmd
	procDone      chan error
	procPID       int
	lastErrLine   string
	lastLogAt     time.Time
	lastErrLogAt  time.Time
	lastSeenStart time.Time
}

func newRunner(ctx context.Context, cancel context.CancelFunc, cam config.Camera, sig string,
	cfg config.RecordingConfig, st *storage.Manager, log *logx.Logger) *runner {
	return &runner{
		ctx: ctx, cancel: cancel, cam: cam, sig: sig, cfg: cfg, st: st, log: log,
		done: make(chan struct{}),
		status: Status{
			CameraID: cam.ID, State: StateStarting, Message: "запуск",
			UpdatedAt: time.Now(),
		},
	}
}

func (r *runner) setStatus(state, msg string) {
	r.mu.Lock()
	r.status.State = state
	r.status.Message = msg
	r.status.UpdatedAt = time.Now()
	r.mu.Unlock()
}

func (r *runner) currentStatus() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	st := r.status
	if r.procPID > 0 {
		st.PID = r.procPID
	}
	return st
}

func (r *runner) pid() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.procPID
}

func (r *runner) run() {
	defer close(r.done)
	failures := 0
	backoff := 2 * time.Second
	maxBackoff := time.Duration(r.cfg.MaxBackoffSeconds) * time.Second
	if maxBackoff < 2*time.Second {
		maxBackoff = 30 * time.Second
	}
	for {
		if r.ctx.Err() != nil {
			return
		}
		root, err := r.st.PrepareDirs(r.cam.ID)
		if err != nil {
			state, msg := storageState(err)
			r.setStatus(state, msg)
			if !sleepCtx(r.ctx, 2*time.Second) {
				return
			}
			continue
		}
		if r.cam.RecordMode == config.RecordSchedule && !config.ScheduleActive(r.cam.Schedule, time.Now()) {
			r.setStatus(StateWaitingSchedule, "вне расписания")
			if !sleepCtx(r.ctx, 2*time.Second) {
				return
			}
			continue
		}
		r.setStatus(StateStarting, "запуск ffmpeg")
		if err := r.startProcess(root); err != nil {
			failures++
			r.setError("не удалось запустить ffmpeg: " + err.Error())
			r.setStatus(StateError, "ffmpeg не запущен")
			backoff = calcBackoff(failures, maxBackoff)
			r.log.Warn("камера %s: запуск ffmpeg: %v", r.cam.ID, err)
			if !sleepCtx(r.ctx, backoff) {
				return
			}
			continue
		}
		r.setStatus(StateRecording, "")
		restart, intentional, reason := r.supervise(root, &failures)
		if r.ctx.Err() != nil {
			return
		}
		if intentional {
			if reason == "" {
				reason = "остановлено"
			}
			// Re-evaluate immediately. prepareDirs or the schedule check above
			// will produce the precise state; avoid a tight loop.
			if !sleepCtx(r.ctx, 500*time.Millisecond) {
				return
			}
			continue
		}
		if restart {
			failures++
			backoff = calcBackoff(failures, maxBackoff)
			r.setStatus(StateReconnecting, reason)
			if !sleepCtx(r.ctx, backoff) {
				return
			}
		}
	}
}

func storageState(err error) (string, string) {
	switch {
	case errors.Is(err, storage.ErrNotConfigured):
		return StateStorageNotConfigured, "хранилище не настроено"
	case errors.Is(err, storage.ErrLowSpace):
		return StateStorageLow, "свободного места меньше резерва"
	default:
		return StateStorageMissing, err.Error()
	}
}

func calcBackoff(failures int, max time.Duration) time.Duration {
	if failures < 1 {
		return 2 * time.Second
	}
	d := 2 * time.Second
	for i := 1; i < failures && d < max; i++ {
		d *= 2
	}
	if d > max {
		d = max
	}
	return d
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (r *runner) setError(msg string) {
	msg = logx.Redact(msg)
	if len(msg) > 500 {
		msg = msg[:500]
	}
	r.mu.Lock()
	r.status.LastError = msg
	r.status.UpdatedAt = time.Now()
	r.mu.Unlock()
}

func escapePercent(s string) string { return strings.ReplaceAll(s, "%", "%%") }

func (r *runner) args(dir string) []string {
	pattern := filepath.Join(escapePercent(dir), "%Y%m%d-%H%M%S.mp4")
	timeoutUS := strconv.FormatInt((10 * time.Second).Microseconds(), 10)
	return []string{
		"-hide_banner", "-loglevel", "warning", "-nostdin",
		"-rtsp_transport", "tcp", "-timeout", timeoutUS,
		"-i", r.cam.MainURL,
		"-map", "0:v:0?", "-map", "0:a:0?",
		// Video is stream-copied. Audio is converted to AAC because many IP
		// cameras send G.711/PCM, which the MP4 muxer cannot store; copying it
		// makes FFmpeg fail with "Could not write header".
		"-c:v", "copy",
		"-c:a", "aac",
		"-b:a", "48k",
		"-f", "segment",
		"-segment_time", strconv.Itoa(r.cfg.SegmentSeconds),
		"-segment_atclocktime", "1",
		"-reset_timestamps", "1",
		"-strftime", "1",
		"-segment_format", "mp4",
		"-segment_format_options", "movflags=+frag_keyframe+empty_moov+default_base_moof",
		pattern,
	}
}

func (r *runner) startProcess(root string) error {
	cmd := exec.Command(r.cfg.FFmpeg, r.args(root)...)
	cmd.Env = append(os.Environ(), "TZ=UTC")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	lastSeen := newestSegmentStart(root)
	r.mu.Lock()
	r.cmd = cmd
	r.procDone = done
	r.procPID = cmd.Process.Pid
	r.lastSeenStart = lastSeen
	r.lastErrLine = ""
	r.lastLogAt = time.Time{}
	r.status.LastSegmentAt = time.Time{}
	r.status.StartedAt = start.UTC()
	r.status.PID = cmd.Process.Pid
	r.status.Message = ""
	r.status.LastError = ""
	r.status.UpdatedAt = time.Now()
	r.mu.Unlock()
	go r.readStderr(stderr)
	return nil
}

func (r *runner) readStderr(pipe io.Reader) {
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	logged := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		r.mu.Lock()
		r.lastErrLine = line
		now := time.Now()
		if logged < 3 || now.Sub(r.lastLogAt) >= 5*time.Second {
			r.lastLogAt = now
			logged++
			r.mu.Unlock()
			r.log.Warn("ffmpeg[%s]: %s", r.cam.ID, line)
		} else {
			r.mu.Unlock()
		}
	}
}

// supervise waits for process exit, schedule end or a stalled segment stream.
// restart=true means the process should be restarted with backoff. intentional
// stops (storage lost, schedule ended) are handled without error backoff.
func (r *runner) supervise(root string, failures *int) (restart, intentional bool, reason string) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	procStart := time.Now()
	lastProgress := procStart
	lastDirMtime := time.Time{}
	if fi, err := os.Stat(root); err == nil {
		lastDirMtime = fi.ModTime()
	}
	staleAfter := time.Duration(r.cfg.StaleSegments)*time.Duration(r.cfg.SegmentSeconds)*time.Second + 30*time.Second
	lastSeen := time.Time{}
	r.mu.Lock()
	lastSeen = r.lastSeenStart
	r.mu.Unlock()
	for {
		select {
		case <-r.ctx.Done():
			r.stopCurrent()
			return false, true, ""
		case err := <-r.procDone:
			r.mu.Lock()
			r.cmd = nil
			r.procDone = nil
			r.procPID = 0
			lastErr := r.lastErrLine
			r.mu.Unlock()
			r.setStatus(StateReconnecting, "ffmpeg завершился")
			if err != nil {
				if lastErr != "" {
					r.setError(lastErr)
				} else {
					r.setError("ffmpeg: " + err.Error())
				}
			} else {
				r.setError("ffmpeg завершился без ошибки")
			}
			return true, false, "поток прерван, переподключение"
		case <-ticker.C:
			if r.ctx.Err() != nil {
				r.stopCurrent()
				return false, true, ""
			}
			if fi, err := os.Stat(root); err == nil {
				if !fi.ModTime().Equal(lastDirMtime) {
					lastDirMtime = fi.ModTime()
					newest := newestSegmentStart(root)
					if newest.After(lastSeen) {
						lastSeen = newest
						lastProgress = time.Now()
						*failures = 0
						r.mu.Lock()
						r.lastSeenStart = newest
						r.status.LastSegmentAt = newest.UTC()
						r.status.UpdatedAt = time.Now()
						r.mu.Unlock()
					}
				}
			}
			rootNow, err := r.st.PrepareDirs(r.cam.ID)
			if err != nil {
				r.stopCurrent()
				state, msg := storageState(err)
				r.setStatus(state, msg)
				return false, true, ""
			}
			if rootNow != root {
				r.stopCurrent()
				return false, true, "хранилище перенастроено"
			}
			if r.cam.RecordMode == config.RecordSchedule && !config.ScheduleActive(r.cam.Schedule, time.Now()) {
				r.stopCurrent()
				r.setStatus(StateWaitingSchedule, "вне расписания")
				return false, true, ""
			}
			if time.Since(lastProgress) > staleAfter {
				r.setError(fmt.Sprintf("нет новых сегментов более %s", staleAfter.Round(time.Second)))
				r.stopCurrent()
				return true, false, "остановка записи: нет новых сегментов"
			}
			// Clear LastError after a successful segment appears.
			if !lastProgress.Equal(procStart) {
				r.mu.Lock()
				if r.status.LastError != "" {
					r.status.LastError = ""
				}
				r.mu.Unlock()
			}
		}
	}
}

func (r *runner) stopCurrent() {
	r.mu.Lock()
	cmd, done := r.cmd, r.procDone
	if cmd == nil || cmd.Process == nil {
		r.cmd, r.procDone, r.procPID = nil, nil, 0
		r.mu.Unlock()
		return
	}
	r.mu.Unlock()
	// SIGTERM lets FFmpeg close the fragmented MP4 cleanly.
	if cmd.Process.Pid > 0 {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM); err != nil {
			_ = cmd.Process.Signal(syscall.SIGTERM)
		}
	}
	timer := time.NewTimer(4 * time.Second)
	select {
	case <-done:
		timer.Stop()
	case <-timer.C:
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
	r.mu.Lock()
	r.cmd, r.procDone, r.procPID = nil, nil, 0
	r.mu.Unlock()
}

func newestSegmentStart(dir string) time.Time {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return time.Time{}
	}
	var newest time.Time
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".mp4") {
			continue
		}
		t, err := time.ParseInLocation("20060102-150405", strings.TrimSuffix(name, ".mp4"), time.UTC)
		if err != nil {
			continue
		}
		if t.After(newest) {
			newest = t
		}
	}
	return newest
}

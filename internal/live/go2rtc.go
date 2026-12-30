// Package live supervises go2rtc for browser playback. Only go2rtc's API is
// used, bound to loopback; the NVR's HTTP server proxies two whitelisted paths
// (/api/ws and /api/frame.jpeg) after its own authentication.
package live

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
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
	"github.com/vitosamin/netcraze-nvr-manager/internal/fsutil"
	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
)

const (
	StateDisabled     = "disabled"
	StateSuspended    = "suspended"
	StateNoSources    = "no_sources"
	StateStarting     = "starting"
	StateRunning      = "running"
	StateReconnecting = "reconnecting"
	StateUnavailable  = "unavailable"
	StateError        = "error"
)

type Status struct {
	Enabled   bool      `json:"enabled"`
	Suspended bool      `json:"suspended"`
	Ready     bool      `json:"ready"`
	State     string    `json:"state"`
	Message   string    `json:"message,omitempty"`
	Transport string    `json:"transport"`
	PID       int       `json:"pid,omitempty"`
	APIListen string    `json:"api_listen"`
	Sources   int       `json:"sources"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Manager struct {
	log        *logx.Logger
	runtimeDir string
	ctx        context.Context
	cancel     context.CancelFunc
	loopDone   chan struct{}

	mu            sync.Mutex
	cfg           config.LiveConfig
	sources       map[string]string
	suspended     bool
	suspendReason string
	state         Status
	ready         bool
	apiAddr       string
	apiURL        string
	wake          chan struct{}
	started       bool
}

func New(cfg config.LiveConfig, log *logx.Logger, runtimeDir string) *Manager {
	m := &Manager{
		log: log, runtimeDir: runtimeDir, cfg: cfg, sources: map[string]string{},
		wake: make(chan struct{}, 1), loopDone: make(chan struct{}),
	}
	m.state = Status{
		Enabled: cfg.Enabled, Transport: cfg.Transport, APIListen: cfg.APIListen,
		State: StateDisabled, UpdatedAt: time.Now(),
	}
	m.apiURL = apiURLFrom(cfg.APIListen)
	m.apiAddr = apiAddrFrom(cfg.APIListen)
	return m
}

func apiAddrFrom(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func apiURLFrom(listen string) string {
	return "http://" + apiAddrFrom(listen) + "/api"
}

func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.started = true
	m.loopDone = make(chan struct{})
	m.mu.Unlock()
	go m.loop()
}

func (m *Manager) Stop() {
	m.mu.Lock()
	if !m.started {
		m.mu.Unlock()
		return
	}
	cancel := m.cancel
	done := m.loopDone
	m.started = false
	m.cancel = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	select {
	case <-done:
	case <-time.After(8 * time.Second):
	}
}

func (m *Manager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Apply replaces the stream map and go2rtc settings. The supervisor stops and
// starts go2rtc only if it is actually running with different parameters.
func (m *Manager) Apply(cfg config.LiveConfig, sources map[string]string) {
	cp := make(map[string]string, len(sources))
	for k, v := range sources {
		cp[k] = v
	}
	m.mu.Lock()
	if m.cfg == cfg && mapsEqual(m.sources, cp) {
		m.mu.Unlock()
		return
	}
	wasReady := m.ready
	m.cfg = cfg
	m.sources = cp
	m.apiURL = apiURLFrom(cfg.APIListen)
	m.apiAddr = apiAddrFrom(cfg.APIListen)
	if wasReady && cfg.Enabled && len(cp) > 0 {
		// Close the window between Apply and the supervisor restart: no new
		// proxy traffic should hit the process that is about to be replaced.
		m.ready = false
		m.state.State = StateStarting
		m.state.Message = "перезапуск go2rtc"
		m.state.UpdatedAt = time.Now()
	}
	m.mu.Unlock()
	m.signal()
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func (m *Manager) Suspend(reason string) {
	m.mu.Lock()
	if m.suspended {
		m.mu.Unlock()
		return
	}
	m.suspended = true
	m.suspendReason = reason
	m.mu.Unlock()
	m.log.Warn("live-просмотр приостановлен защитой ресурсов: %s", reason)
	m.signal()
}

func (m *Manager) Resume() {
	m.mu.Lock()
	if !m.suspended {
		m.mu.Unlock()
		return
	}
	m.suspended = false
	m.suspendReason = ""
	m.mu.Unlock()
	m.log.Info("live-просмотр возобновлён")
	m.signal()
}

func (m *Manager) Suspended() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.suspended
}

func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.state
	st.Enabled = m.cfg.Enabled
	st.Transport = m.cfg.Transport
	st.APIListen = m.cfg.APIListen
	st.Suspended = m.suspended
	st.Ready = m.ready
	st.Sources = len(m.sources)
	if m.suspended && st.State != StateDisabled {
		st.State = StateSuspended
		if m.suspendReason != "" {
			st.Message = "приостановлено защитой ресурсов: " + m.suspendReason
		}
	}
	return st
}

func (m *Manager) Upstream() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.ready || m.suspended || !m.cfg.Enabled {
		return "", false
	}
	return m.apiAddr, true
}

func (m *Manager) SourceNames() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]bool, len(m.sources))
	for k := range m.sources {
		out[k] = true
	}
	return out
}

func (m *Manager) setState(state, msg string, ready bool) {
	m.mu.Lock()
	if m.ready != ready || m.state.State != state {
		if state == StateRunning && ready {
			m.log.Info("go2rtc готов к просмотру")
		}
	}
	m.state.State = state
	m.state.Message = msg
	switch state {
	case StateDisabled, StateSuspended, StateNoSources, StateReconnecting, StateUnavailable, StateError:
		m.state.PID = 0
	}
	m.state.UpdatedAt = time.Now()
	m.ready = ready
	m.mu.Unlock()
}

type snapshot struct {
	cfg       config.LiveConfig
	sources   map[string]string
	suspended bool
	reason    string
}

func (m *Manager) snapshot() snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	src := make(map[string]string, len(m.sources))
	for k, v := range m.sources {
		src[k] = v
	}
	return snapshot{cfg: m.cfg, sources: src, suspended: m.suspended, reason: m.suspendReason}
}

func (m *Manager) loop() {
	defer close(m.loopDone)
	defer m.cleanupConfig()
	failures := 0
	for {
		if m.ctx.Err() != nil {
			m.setState(StateDisabled, "", false)
			return
		}
		snap := m.snapshot()
		switch {
		case !snap.cfg.Enabled:
			m.setState(StateDisabled, "live-просмотр отключён", false)
			m.wait(0)
			continue
		case snap.suspended:
			m.setState(StateSuspended, "приостановлено защитой ресурсов", false)
			m.wait(0)
			continue
		case len(snap.sources) == 0:
			m.setState(StateNoSources, "нет камер с доступным потоком для просмотра", false)
			m.wait(0)
			continue
		}
		if err := m.writeConfig(snap.cfg, snap.sources); err != nil {
			m.setState(StateError, "не удалось записать конфигурацию go2rtc: "+logx.Redact(err.Error()), false)
			failures++
			m.wait(m.backoff(failures))
			continue
		}
		proc, err := m.startProc(snap.cfg)
		if err != nil {
			state := StateError
			if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
				state = StateUnavailable
			}
			m.setState(state, "go2rtc: "+logx.Redact(err.Error()), false)
			failures++
			m.log.Warn("live: запуск go2rtc: %v", err)
			m.wait(m.backoff(failures))
			continue
		}
		m.setState(StateStarting, "", false)
		startedAt := time.Now()
		ready := false
		health := time.NewTicker(2 * time.Second)
	notReady:
		for {
			select {
			case <-m.ctx.Done():
				health.Stop()
				proc.stop()
				m.cleanupConfig()
				m.setState(StateDisabled, "", false)
				return
			case <-m.wake:
				health.Stop()
				proc.stop()
				m.cleanupConfig()
				break notReady
			case err := <-proc.done:
				health.Stop()
				m.cleanupConfig()
				m.setState(StateReconnecting, "go2rtc завершился", false)
				if err != nil {
					m.log.Warn("live: go2rtc завершился: %v", err)
				}
				// A process that ran for a while is a fresh failure, not an
				// exponentially growing restart loop.
				if time.Since(startedAt) > 60*time.Second {
					failures = 0
				}
				failures++
				m.wait(m.backoff(failures))
				goto next
			case <-health.C:
				if m.checkReady() {
					if !ready {
						ready = true
						failures = 0
						m.setState(StateRunning, "", true)
					}
				} else if ready {
					ready = false
					m.setState(StateStarting, "go2rtc не отвечает", false)
				} else if time.Since(startedAt) > 30*time.Second {
					health.Stop()
					proc.stop()
					m.cleanupConfig()
					m.setState(StateError, "go2rtc не стал готов за 30 секунд", false)
					failures++
					m.wait(m.backoff(failures))
					goto next
				}
			}
		}
	next:
	}
}

func (m *Manager) backoff(failures int) time.Duration {
	if failures < 1 {
		failures = 1
	}
	d := 2 * time.Second
	for i := 1; i < failures && d < 60*time.Second; i++ {
		d *= 2
	}
	if d > 60*time.Second {
		d = 60 * time.Second
	}
	return d
}

// wait waits for a config change, cancellation or a restart backoff. With
// delay <= 0 it waits only for wake/cancel.
func (m *Manager) wait(delay time.Duration) {
	var timer <-chan time.Time
	if delay > 0 {
		t := time.NewTimer(delay)
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-m.ctx.Done():
	case <-m.wake:
	case <-timer:
	}
}

func (m *Manager) configPath() string { return filepath.Join(m.runtimeDir, "go2rtc.yaml") }

func (m *Manager) cleanupConfig() {
	_ = os.Remove(m.configPath())
}

func (m *Manager) writeConfig(cfg config.LiveConfig, sources map[string]string) error {
	if err := os.MkdirAll(m.runtimeDir, 0o700); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("log:\n  level: warning\n  format: text\n")
	b.WriteString("api:\n  listen: " + strconv.Quote(cfg.APIListen) + "\n")
	b.WriteString("rtsp:\n  listen: " + strconv.Quote(cfg.RTSPListen) + "\n")
	b.WriteString("webrtc:\n")
	if cfg.Transport == "webrtc" {
		b.WriteString("  listen: " + strconv.Quote(cfg.WebRTCListen) + "\n")
		if strings.TrimSpace(cfg.WebRTCPublic) != "" {
			b.WriteString("  candidates:\n    - " + strconv.Quote(strings.TrimSpace(cfg.WebRTCPublic)) + "\n")
		}
	} else {
		// MSE/HLS need no WebRTC ICE socket. An empty listen value disables the
		// WebRTC server module in go2rtc.
		b.WriteString("  listen: \"\"\n")
	}
	b.WriteString("streams:\n")
	ids := make([]string, 0, len(sources))
	for id := range sources {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		b.WriteString("  " + strconv.Quote(id) + ": " + strconv.Quote(sources[id]) + "\n")
	}
	return fsutil.WriteFileAtomic(m.configPath(), []byte(b.String()), 0o600)
}

type liveProc struct {
	cmd    *exec.Cmd
	done   chan error
	stderr io.ReadCloser
	mu     sync.Mutex
	last   string
}

func (p *liveProc) stop() {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return
	}
	pid := p.cmd.Process.Pid
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		_ = p.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-p.done:
	case <-time.After(4 * time.Second):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
		}
	}
}

func (m *Manager) startProc(cfg config.LiveConfig) (*liveProc, error) {
	cmd := exec.Command(cfg.Go2rtc, "-c", m.configPath())
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &liveProc{cmd: cmd, done: make(chan error, 1), stderr: stderr}
	go func() { p.done <- cmd.Wait() }()
	go m.readStderr(p)
	m.mu.Lock()
	m.state.PID = cmd.Process.Pid
	m.mu.Unlock()
	return p, nil
}

func (m *Manager) readStderr(p *liveProc) {
	sc := bufio.NewScanner(p.stderr)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	var lastLog time.Time
	count := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		p.mu.Lock()
		p.last = line
		p.mu.Unlock()
		if count < 3 || time.Since(lastLog) > 10*time.Second {
			lastLog = time.Now()
			count++
			m.log.Warn("go2rtc: %s", line)
		}
	}
}

func (m *Manager) checkReady() bool {
	m.mu.Lock()
	url := m.apiURL
	m.mu.Unlock()
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return false
	}
	return true
}

// DebugState is used by tests to avoid exposing internals through the API.
func (m *Manager) DebugState() string {
	st := m.Status()
	b, _ := json.Marshal(st)
	return string(b)
}

var _ = fmt.Sprintf

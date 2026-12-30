// Package monitor samples CPU, memory, temperature, network and recorder I/O
// and implements the overload guard. The guard only sheds secondary NVR work
// (live viewing); recording continues.
package monitor

import (
	"context"
	"sync"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
	"github.com/vitosamin/netcraze-nvr-manager/internal/sysinfo"
)

type ProcessRef struct {
	CameraID string
	PID      int
}

type ProcessProvider func() []ProcessRef

type Sample struct {
	Time              time.Time `json:"time"`
	CPUPercent        float64   `json:"cpu_percent"`
	RecorderCPU       float64   `json:"recorder_cpu_percent"`
	MemUsedPercent    float64   `json:"mem_used_percent"`
	MemTotalBytes     uint64    `json:"mem_total_bytes"`
	MemAvailableBytes uint64    `json:"mem_available_bytes"`
	TempC             *float64  `json:"temp_c"`
	TempSource        string    `json:"temp_source,omitempty"`
	NetRxBps          uint64    `json:"net_rx_bps"`
	NetTxBps          uint64    `json:"net_tx_bps"`
	RecorderBps       uint64    `json:"recorder_write_bps"`
	Load1             float64   `json:"load1"`
	Load5             float64   `json:"load5"`
	Load15            float64   `json:"load15"`
	UptimeSeconds     float64   `json:"uptime_seconds"`
}

type Monitor struct {
	cfg     config.MonitorConfig
	log     *logx.Logger
	procs   ProcessProvider
	history []Sample
	latest  Sample
	mu      sync.RWMutex
	guard   bool
	// guard counters
	highCount   int
	okCount     int
	lastProcIO  map[int]uint64
	lastProcCPU map[int]uint64
	prevCPU     sysinfo.CPUStat
	prevNetRX   uint64
	prevNetTX   uint64
	initialized bool
	lastSample  time.Time
	cpuCount    int
}

func New(cfg config.MonitorConfig, log *logx.Logger, procs ProcessProvider) *Monitor {
	if cfg.IntervalSeconds <= 0 {
		cfg.IntervalSeconds = 5
	}
	return &Monitor{
		cfg: cfg, log: log, procs: procs,
		lastProcIO: map[int]uint64{}, lastProcCPU: map[int]uint64{},
	}
}

func (m *Monitor) Config() config.MonitorConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cfg
}

func (m *Monitor) Configure(cfg config.MonitorConfig) {
	m.mu.Lock()
	old := m.cfg
	m.cfg = cfg
	if old.CPUHighPercent != cfg.CPUHighPercent || old.CPURecoverPercent != cfg.CPURecoverPercent ||
		old.MemLowPercent != cfg.MemLowPercent || old.MemRecoverPercent != cfg.MemRecoverPercent ||
		old.GuardEnabled != cfg.GuardEnabled {
		m.guard = false
		m.highCount, m.okCount = 0, 0
	}
	m.mu.Unlock()
}

func (m *Monitor) Run(ctx context.Context) {
	interval := time.Duration(m.Config().IntervalSeconds) * time.Second
	// Take the first sample immediately so the UI is not empty at startup.
	m.sample()
	t := time.NewTimer(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.sample()
			interval = time.Duration(m.Config().IntervalSeconds) * time.Second
			if interval < 2*time.Second {
				interval = 5 * time.Second
			}
			t.Reset(interval)
		}
	}
}

func (m *Monitor) sample() {
	now := time.Now()
	cpu, _ := sysinfo.ReadCPU()
	mem, _ := sysinfo.ReadMem()
	rx, tx, _ := sysinfo.ReadNetwork()
	l1, l5, l15 := sysinfo.ReadLoad()
	up := sysinfo.ReadUptime()
	temp, tempSrc, tempOK := sysinfo.ReadTemperature()
	s := Sample{
		Time: now, Load1: l1, Load5: l5, Load15: l15, UptimeSeconds: up,
		MemTotalBytes: mem.Total, MemAvailableBytes: mem.Available,
	}
	if mem.Total > 0 {
		s.MemUsedPercent = float64(mem.Total-mem.Available) / float64(mem.Total) * 100
	}
	if tempOK {
		v := temp
		s.TempC = &v
		s.TempSource = tempSrc
	}
	var refs []ProcessRef
	if m.procs != nil {
		refs = m.procs()
	}
	m.mu.Lock()
	dt := 0.0
	if m.initialized && !m.lastSample.IsZero() {
		dt = now.Sub(m.lastSample).Seconds()
	}
	if !m.initialized {
		m.initialized = true
		m.cpuCount = sysinfo.NumCPU()
		if m.cpuCount < 1 {
			m.cpuCount = 1
		}
	} else {
		s.CPUPercent = sysinfo.CPUPercent(m.prevCPU, cpu)
		if dt > 0 {
			if rx >= m.prevNetRX && tx >= m.prevNetTX {
				s.NetRxBps = uint64(float64(rx-m.prevNetRX) / dt)
				s.NetTxBps = uint64(float64(tx-m.prevNetTX) / dt)
			}
		}
	}
	// Per-process CPU and write throughput. A restarted recorder gets a new
	// PID; stale entries are dropped to keep the maps bounded.
	if dt > 0 && len(refs) > 0 {
		active := map[int]bool{}
		var writeDelta, cpuTicks float64
		for _, ref := range refs {
			active[ref.PID] = true
			if wb, err := sysinfo.ReadProcessIO(ref.PID); err == nil {
				if prev, ok := m.lastProcIO[ref.PID]; ok && wb >= prev {
					writeDelta += float64(wb - prev)
				}
				m.lastProcIO[ref.PID] = wb
			}
			if ticks, err := sysinfo.ReadProcessCPUTicks(ref.PID); err == nil {
				if prev, ok := m.lastProcCPU[ref.PID]; ok && ticks >= prev {
					cpuTicks += float64(ticks - prev)
				} else {
					m.lastProcCPU[ref.PID] = ticks
				}
				m.lastProcCPU[ref.PID] = ticks
			}
		}
		for pid := range m.lastProcIO {
			if !active[pid] {
				delete(m.lastProcIO, pid)
			}
		}
		for pid := range m.lastProcCPU {
			if !active[pid] {
				delete(m.lastProcCPU, pid)
			}
		}
		s.RecorderBps = uint64(writeDelta / dt)
		// USER_HZ is 100 on the router kernels targeted here. Log this value
		// once in docs; the CPU percentage is of all cores combined.
		s.RecorderCPU = (cpuTicks / 100.0) / dt * 100.0 / float64(m.cpuCount)
		if s.RecorderCPU < 0 {
			s.RecorderCPU = 0
		}
	}
	m.prevCPU = cpu
	m.prevNetRX, m.prevNetTX = rx, tx
	m.lastSample = now

	// Guard thresholds use 3 consecutive overloaded samples and 6 consecutive
	// recovered samples; this avoids reacting to a short archive scan spike.
	memAvailPercent := float64(0)
	if s.MemTotalBytes > 0 {
		memAvailPercent = float64(s.MemAvailableBytes) / float64(s.MemTotalBytes) * 100
	}
	over := s.CPUPercent >= m.cfg.CPUHighPercent ||
		(s.MemTotalBytes > 0 && memAvailPercent < float64(m.cfg.MemLowPercent))
	recovered := s.CPUPercent <= m.cfg.CPURecoverPercent &&
		(s.MemTotalBytes == 0 || memAvailPercent >= float64(m.cfg.MemRecoverPercent))
	wasGuard := m.guard
	if m.cfg.GuardEnabled {
		if !m.guard {
			if over {
				m.highCount++
				if m.highCount >= 3 {
					m.guard = true
					m.highCount = 0
					m.okCount = 0
				}
			} else {
				m.highCount = 0
			}
		} else {
			if recovered {
				m.okCount++
				if m.okCount >= 6 {
					m.guard = false
					m.okCount = 0
					m.highCount = 0
				}
			} else {
				m.okCount = 0
			}
		}
	} else {
		m.guard = false
		m.highCount = 0
		m.okCount = 0
	}
	m.history = append(m.history, s)
	const maxHistory = 240
	if len(m.history) > maxHistory {
		m.history = append([]Sample(nil), m.history[len(m.history)-maxHistory:]...)
	}
	m.latest = s
	if wasGuard != m.guard {
		if m.guard {
			m.log.Warn("защита ресурсов: высокая нагрузка (CPU %.0f%%, память %.0f%%), live-просмотр приостановлен", s.CPUPercent, s.MemUsedPercent)
		} else {
			m.log.Info("защита ресурсов: нагрузка снизилась, live-просмотр возобновлён")
		}
	}
	m.mu.Unlock()
}

func (m *Monitor) Latest() Sample {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.latest
}

func (m *Monitor) History() []Sample {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]Sample(nil), m.history...)
}

func (m *Monitor) Guard() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.guard
}

func maxUint64(a, b uint64) uint64 {
	if a > b {
		return a
	}
	return b
}

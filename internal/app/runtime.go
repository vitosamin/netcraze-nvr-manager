package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/events"
	"github.com/vitosamin/netcraze-nvr-manager/internal/onvif"
	"github.com/vitosamin/netcraze-nvr-manager/internal/probe"
	"github.com/vitosamin/netcraze-nvr-manager/internal/recorder"
)

const (
	EventStateNone        = "none"
	EventStateUnsupported = "unsupported"
	EventStateConnecting  = "connecting"
	EventStateSubscribed  = "subscribed"
	EventStateError       = "error"
)

type RuntimeInfo struct {
	Probe      probe.Info `json:"probe"`
	ProbeError string     `json:"probe_error,omitempty"`
	ProbeAt    time.Time  `json:"probe_at,omitempty"`
	EventState string     `json:"event_state"`
	EventError string     `json:"event_error,omitempty"`
	Motion     bool       `json:"motion"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

type runtimeState struct {
	info        RuntimeInfo
	eventSig    string
	eventCtx    context.Context
	eventCancel context.CancelFunc
}

func (a *App) removeRuntimeInfo(id string) {
	a.rtMu.Lock()
	if rs, ok := a.rt[id]; ok {
		if rs.eventCancel != nil {
			rs.eventCancel()
		}
		delete(a.rt, id)
	}
	a.rtMu.Unlock()
}

func (a *App) Runtime(id string) RuntimeInfo {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	rs, ok := a.rt[id]
	if !ok {
		return RuntimeInfo{EventState: EventStateNone}
	}
	return rs.info
}

func (a *App) withRuntime(id string, fn func(*RuntimeInfo)) {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	rs, ok := a.rt[id]
	if !ok {
		rs = &runtimeState{info: RuntimeInfo{EventState: EventStateNone}}
		a.rt[id] = rs
	}
	fn(&rs.info)
	rs.info.UpdatedAt = time.Now()
}

// ProbeCameraNow runs ffprobe against the camera's main stream on explicit
// request and stores the result.
func (a *App) ProbeCameraNow(ctx context.Context, id string) (probe.Info, error) {
	cam, ok := a.Camera(id)
	if !ok {
		return probe.Info{}, errors.New("камера не найдена")
	}
	cfg := a.Config()
	info, err := probe.Probe(ctx, cfg.Recording.FFprobe, cam.MainURL, 15*time.Second)
	if err != nil {
		msg := onvif.SafeError(err)
		a.withRuntime(id, func(ri *RuntimeInfo) {
			ri.ProbeError = msg
			ri.ProbeAt = time.Now()
		})
		return probe.Info{}, errors.New(msg)
	}
	a.withRuntime(id, func(ri *RuntimeInfo) {
		ri.Probe = info
		ri.ProbeError = ""
		ri.ProbeAt = time.Now()
	})
	return info, nil
}

func (a *App) probeLoop(ctx context.Context) {
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.probeKick:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(15 * time.Second)
		case <-timer.C:
			if !a.Monitor.Guard() {
				a.probeAll(ctx)
			}
			interval := time.Duration(a.Config().Recording.ProbeSeconds) * time.Second
			if interval < 30*time.Second {
				interval = 300 * time.Second
			}
			if a.guardActiveState() {
				interval = 30 * time.Second
			}
			timer.Reset(interval)
		}
	}
}

func (a *App) probeAll(ctx context.Context) {
	cfg := a.Config()
	// An RTSP stream is often limited to one or two connections per camera.
	// While the recorder owns the main stream, probing it again makes many
	// cameras reject the extra session and turns a working camera into a
	// false "offline" state.
	busy := make(map[string]bool)
	for _, st := range a.Recorder.Status() {
		if st.State == recorder.StateRecording || st.State == recorder.StateStarting {
			busy[st.CameraID] = true
		}
	}
	for _, cam := range a.Cameras() {
		if ctx.Err() != nil || a.Monitor.Guard() {
			return
		}
		if !cam.Enabled {
			continue
		}
		if busy[cam.ID] {
			continue
		}
		pctx, cancel := context.WithTimeout(ctx, 18*time.Second)
		info, err := probe.Probe(pctx, cfg.Recording.FFprobe, cam.MainURL, 15*time.Second)
		cancel()
		if err != nil {
			msg := onvif.SafeError(err)
			a.withRuntime(cam.ID, func(ri *RuntimeInfo) {
				ri.ProbeError = msg
				ri.ProbeAt = time.Now()
			})
			continue
		}
		a.withRuntime(cam.ID, func(ri *RuntimeInfo) {
			ri.Probe = info
			ri.ProbeError = ""
			ri.ProbeAt = time.Now()
		})
	}
}

type eventSig struct {
	DeviceURL string
	EventsURL string
	Username  string
	Password  string
}

type eventTarget struct {
	cam config.Camera
	sig string
	ctx context.Context
}

// reconcileEvents starts, stops or restarts ONVIF PullPoint subscriptions
// according to the current camera list. It is safe to call on every change.
func (a *App) reconcileEvents() {
	if a.ctx == nil {
		return
	}
	cams := a.Cameras()
	wanted := map[string]eventTarget{}
	for _, cam := range cams {
		if !cam.Enabled {
			continue
		}
		if cam.Source != config.SourceONVIF || cam.ONVIF == nil {
			a.withRuntime(cam.ID, func(ri *RuntimeInfo) {
				ri.EventState = EventStateNone
				ri.Motion = false
			})
			continue
		}
		if !cam.ONVIF.HasEvents || cam.ONVIF.EventsXAddr == "" {
			a.withRuntime(cam.ID, func(ri *RuntimeInfo) {
				ri.EventState = EventStateUnsupported
				ri.Motion = false
			})
			continue
		}
		deviceURL := cam.ONVIF.DeviceXAddr
		if deviceURL == "" {
			deviceURL = onvif.DeviceURL(cam.ONVIF.Host, cam.ONVIF.Port)
		}
		sigBytes, _ := json.Marshal(eventSig{
			DeviceURL: deviceURL, EventsURL: cam.ONVIF.EventsXAddr,
			Username: cam.ONVIF.Username, Password: cam.ONVIF.Password,
		})
		sum := sha256.Sum256(sigBytes)
		wanted[cam.ID] = eventTarget{cam: config.CloneCamera(cam), sig: hex.EncodeToString(sum[:])}
	}

	a.rtMu.Lock()
	for id, rs := range a.rt {
		w, ok := wanted[id]
		if ok && w.sig == rs.eventSig && rs.eventCancel != nil {
			continue
		}
		if rs.eventCancel != nil {
			rs.eventCancel()
			rs.eventCancel = nil
		}
		rs.eventSig = ""
		if !ok {
			rs.info.EventState = EventStateNone
			rs.info.Motion = false
			rs.info.UpdatedAt = time.Now()
		}
	}
	var starts []eventTarget
	for id, w := range wanted {
		rs, ok := a.rt[id]
		if !ok {
			rs = &runtimeState{info: RuntimeInfo{EventState: EventStateConnecting}}
			a.rt[id] = rs
		}
		if rs.eventCancel != nil && rs.eventSig == w.sig {
			continue
		}
		ctx, cancel := context.WithCancel(a.ctx)
		rs.eventCtx = ctx
		rs.eventCancel = cancel
		rs.eventSig = w.sig
		rs.info.EventState = EventStateConnecting
		rs.info.EventError = ""
		rs.info.Motion = false
		rs.info.UpdatedAt = time.Now()
		w.ctx = ctx
		starts = append(starts, w)
	}
	a.rtMu.Unlock()
	for _, w := range starts {
		go a.runEventWatcher(w.ctx, w.cam)
	}
}

func (a *App) runEventWatcher(ctx context.Context, cam config.Camera) {
	if cam.ONVIF == nil {
		return
	}
	deviceURL := cam.ONVIF.DeviceXAddr
	if deviceURL == "" {
		deviceURL = onvif.DeviceURL(cam.ONVIF.Host, cam.ONVIF.Port)
	}
	client := onvif.NewClient(deviceURL, cam.ONVIF.Username, cam.ONVIF.Password)
	lastLog := time.Time{}
	for {
		if ctx.Err() != nil {
			return
		}
		err := client.WatchMotion(ctx, cam.ONVIF.EventsXAddr,
			func() {
				a.withRuntime(cam.ID, func(ri *RuntimeInfo) {
					ri.EventState = EventStateSubscribed
					ri.EventError = ""
				})
				a.Logger.Info("камера %s: подписка на ONVIF-события движения активна", cam.ID)
			},
			func(active bool, at time.Time) {
				a.withRuntime(cam.ID, func(ri *RuntimeInfo) {
					ri.Motion = active
					if ri.EventState != EventStateSubscribed {
						ri.EventState = EventStateSubscribed
						ri.EventError = ""
					}
				})
				if _, err := a.Events.SetMotion(cam.ID, active, events.SourceONVIF, at); err != nil {
					a.Logger.Warn("камера %s: событие движения не сохранено: %v", cam.ID, err)
				}
			})
		if ctx.Err() != nil {
			return
		}
		msg := "ONVIF-события не получены"
		if err != nil {
			msg = onvif.SafeError(err)
		}
		a.withRuntime(cam.ID, func(ri *RuntimeInfo) {
			ri.EventState = EventStateError
			ri.EventError = msg
			ri.Motion = false
		})
		if time.Since(lastLog) > 30*time.Minute {
			lastLog = time.Now()
			a.Logger.Warn("камера %s: подписка на ONVIF-события не удалась: %s", cam.ID, msg)
		}
		// A camera may support events only after a reboot or firmware update;
		// retry rarely without hammering the device.
		t := time.NewTimer(5 * time.Minute)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

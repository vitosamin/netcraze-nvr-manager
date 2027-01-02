// Package app wires configuration, authentication, recording, archive, events,
// live viewing, monitoring and storage into one long-running process.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/archive"
	"github.com/vitosamin/netcraze-nvr-manager/internal/auth"
	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/events"
	"github.com/vitosamin/netcraze-nvr-manager/internal/live"
	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
	"github.com/vitosamin/netcraze-nvr-manager/internal/monitor"
	"github.com/vitosamin/netcraze-nvr-manager/internal/recorder"
	"github.com/vitosamin/netcraze-nvr-manager/internal/storage"
)

type Options struct {
	ConfigDir  string
	StateDir   string
	RuntimeDir string
	Version    string
	Commit     string
	BuildDate  string
}

type App struct {
	ConfigStore *config.Store
	Users       *auth.Store
	Sessions    *auth.Sessions
	Limiter     *auth.Limiter
	Logger      *logx.Logger
	Storage     *storage.Manager
	Archive     *archive.Archive
	Events      *events.Store
	Recorder    *recorder.Manager
	Live        *live.Manager
	Monitor     *monitor.Monitor

	Version    string
	Commit     string
	BuildDate  string
	ConfigDir  string
	StateDir   string
	RuntimeDir string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	probeKick   chan struct{}
	archiveKick chan struct{}

	rtMu sync.Mutex
	rt   map[string]*runtimeState

	guardMu     sync.Mutex
	guardActive bool
}

func New(opts Options) (*App, error) {
	if opts.ConfigDir == "" || opts.StateDir == "" {
		return nil, errors.New("не заданы каталоги конфигурации и состояния")
	}
	if opts.RuntimeDir == "" {
		opts.RuntimeDir = opts.StateDir
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	log, err := logx.New(opts.StateDir)
	if err != nil {
		return nil, fmt.Errorf("журнал: %w", err)
	}
	cfgStore, err := config.Open(opts.ConfigDir)
	if err != nil {
		log.Close()
		return nil, err
	}
	users, err := auth.OpenStore(opts.ConfigDir)
	if err != nil {
		log.Close()
		return nil, err
	}
	cfg := cfgStore.Config()
	sessions := auth.NewSessions(time.Duration(cfg.Server.SessionTTLHours) * time.Hour)
	limiter := auth.NewLimiter(cfg.Server.MaxLoginAttempts, 10*time.Minute)
	st := storage.New(storage.Options{
		Root: cfg.Storage.Root, MinFreeBytes: cfg.Storage.MinFreeBytes, MaxBytes: cfg.Storage.MaxBytes,
	})
	arch := archive.New(log)
	arch.SetRoot(st.ArchiveRoot(), st.ExportsRoot(), cfg.Recording.SegmentSeconds)
	evStore, err := events.Open(opts.StateDir)
	if err != nil {
		log.Close()
		return nil, err
	}
	rec := recorder.New(cfg.Recording, st, log)
	liveMgr := live.New(cfg.Live, log, opts.RuntimeDir)
	mon := monitor.New(cfg.Monitor, log, func() []monitor.ProcessRef {
		procs := rec.Processes()
		out := make([]monitor.ProcessRef, 0, len(procs))
		for _, p := range procs {
			out = append(out, monitor.ProcessRef{CameraID: p.CameraID, PID: p.PID})
		}
		return out
	})
	a := &App{
		ConfigStore: cfgStore, Users: users, Sessions: sessions, Limiter: limiter, Logger: log,
		Storage: st, Archive: arch, Events: evStore, Recorder: rec, Live: liveMgr, Monitor: mon,
		Version: opts.Version, Commit: opts.Commit, BuildDate: opts.BuildDate,
		ConfigDir: opts.ConfigDir, StateDir: opts.StateDir, RuntimeDir: opts.RuntimeDir,
		probeKick: make(chan struct{}, 1), archiveKick: make(chan struct{}, 1),
		rt: map[string]*runtimeState{},
	}
	if created, err := users.Bootstrap(); err != nil {
		log.Close()
		return nil, err
	} else if created {
		log.Warn("создан первый администратор admin; одноразовый пароль: %s (файл доступен только root)", users.InitialPasswordPath())
	}
	return a, nil
}

func (a *App) Start(parent context.Context) {
	a.ctx, a.cancel = context.WithCancel(parent)
	cfg := a.ConfigStore.Config()
	cams := a.ConfigStore.Cameras()
	a.Logger.Info("Netcraze NVR Manager %s запускается; камер: %d", a.Version, len(cams))
	a.Recorder.Start(a.ctx)
	a.Recorder.Apply(cams, cfg.Recording)
	a.Live.Start(a.ctx)
	a.Live.Apply(cfg.Live, a.liveSources(cams))
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		a.Monitor.Run(a.ctx)
	}()
	a.reconcileEvents()
	a.wg.Add(2)
	go func() { defer a.wg.Done(); a.maintenanceLoop(a.ctx) }()
	go func() { defer a.wg.Done(); a.probeLoop(a.ctx) }()
	a.kickArchive()
}

func (a *App) Stop() {
	if a.cancel != nil {
		a.cancel()
	}
	a.Recorder.Stop()
	a.Live.Stop()
	a.wg.Wait()
}

func (a *App) Context() context.Context { return a.ctx }

func (a *App) Config() config.Config { return a.ConfigStore.Config() }

func (a *App) Cameras() []config.Camera { return a.ConfigStore.Cameras() }

func (a *App) Camera(id string) (config.Camera, bool) { return a.ConfigStore.Camera(id) }

func (a *App) liveSources(cams []config.Camera) map[string]string {
	out := map[string]string{}
	for _, cam := range cams {
		if !cam.Enabled {
			continue
		}
		url := cam.MainURL
		if cam.LiveStream == config.LiveSub && cam.SubURL != "" {
			url = cam.SubURL
		}
		if url != "" {
			out[cam.ID] = url
		}
	}
	return out
}

func (a *App) applyRuntime() {
	cfg := a.ConfigStore.Config()
	cams := a.ConfigStore.Cameras()
	a.Storage.Configure(storage.Options{Root: cfg.Storage.Root, MinFreeBytes: cfg.Storage.MinFreeBytes, MaxBytes: cfg.Storage.MaxBytes})
	a.Archive.SetRoot(a.Storage.ArchiveRoot(), a.Storage.ExportsRoot(), cfg.Recording.SegmentSeconds)
	a.Monitor.Configure(cfg.Monitor)
	a.Recorder.Apply(cams, cfg.Recording)
	a.Live.Apply(cfg.Live, a.liveSources(cams))
	a.reconcileEvents()
	a.kickProbe()
	a.kickArchive()
}

// SaveConfig persists general settings and applies everything that can be
// changed at runtime. Changes to the listener, TLS or session lifetime are
// reported as requiring a restart; the old listener stays active until then.
func (a *App) SaveConfig(cfg config.Config) (restartRequired bool, err error) {
	if err := cfg.Validate(); err != nil {
		return false, err
	}
	old := a.ConfigStore.Config()
	restartRequired = old.Server.Listen != cfg.Server.Listen ||
		old.Server.TLSCert != cfg.Server.TLSCert || old.Server.TLSKey != cfg.Server.TLSKey ||
		old.Server.SessionTTLHours != cfg.Server.SessionTTLHours ||
		old.Server.TrustProxyTLS != cfg.Server.TrustProxyTLS ||
		old.Server.MaxLoginAttempts != cfg.Server.MaxLoginAttempts
	if err := a.ConfigStore.SetConfig(cfg); err != nil {
		return false, err
	}
	a.applyRuntime()
	return restartRequired, nil
}

func (a *App) SaveCameras(cams []config.Camera) error {
	for i := range cams {
		c := &cams[i]
		if c.RecordMode == config.RecordMotion && c.Source != config.SourceONVIF {
			return errors.New("запись по движению доступна только для камер с ONVIF-событиями; для RTSP выберите continuous или schedule")
		}
	}
	if err := a.ConfigStore.SetCameras(cams); err != nil {
		return err
	}
	a.applyRuntime()
	return nil
}

func (a *App) DeleteCamera(id string, deleteFiles bool) error {
	cams := a.Cameras()
	idx := -1
	for i := range cams {
		if cams[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("камера не найдена")
	}
	if deleteFiles {
		if _, err := a.Storage.Ready(); err != nil {
			return fmt.Errorf("удалить записи сейчас нельзя: %w", err)
		}
	}
	next := append(append([]config.Camera(nil), cams[:idx]...), cams[idx+1:]...)
	if err := a.SaveCameras(next); err != nil {
		return err
	}
	a.removeRuntimeInfo(id)
	if deleteFiles {
		if err := a.Archive.DeleteCamera(id); err != nil {
			a.Logger.Warn("удаление архива камеры %s: %v", id, err)
			return fmt.Errorf("камера удалена, но архив удалить не удалось: %w", err)
		}
	}
	return nil
}

func (a *App) kickProbe() {
	select {
	case a.probeKick <- struct{}{}:
	default:
	}
}

func (a *App) kickArchive() {
	select {
	case a.archiveKick <- struct{}{}:
	default:
	}
}

func (a *App) guardActiveState() bool {
	a.guardMu.Lock()
	defer a.guardMu.Unlock()
	return a.guardActive
}

func (a *App) setGuardState(v bool) (changed bool) {
	a.guardMu.Lock()
	defer a.guardMu.Unlock()
	changed = a.guardActive != v
	a.guardActive = v
	return changed
}

// StorageRootHint returns the conventional persistent location used by the
// installer; the UI only offers mounted external filesystems as candidates.
func (a *App) StorageRootHint() string {
	root := a.Config().Storage.Root
	if root == "" {
		return "/opt/nvr"
	}
	return root
}

func ensureExecutable(path string) error {
	if path == "" {
		return errors.New("пустой путь")
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return errors.New("это каталог")
	}
	return nil
}

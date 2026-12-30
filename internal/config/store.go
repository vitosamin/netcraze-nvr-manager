package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/fsutil"
	"github.com/vitosamin/netcraze-nvr-manager/internal/secret"
)

const (
	configFileName  = "config.json"
	camerasFileName = "cameras.enc"
	keyFileName     = "master.key"
)

// Store persists general settings in clear JSON and the camera list (which
// contains RTSP/ONVIF credentials) encrypted with a per-installation key.
type Store struct {
	dir string

	mu      sync.RWMutex
	cfg     Config
	cameras []Camera
	sealer  *secret.Sealer
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("каталог конфигурации: %w", err)
	}
	_ = os.Chmod(dir, 0o700)
	key, err := secret.LoadOrCreateKey(filepath.Join(dir, keyFileName))
	if err != nil {
		return nil, err
	}
	sealer, err := secret.New(key)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, sealer: sealer, cfg: Default()}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Dir() string { return s.dir }

func (s *Store) load() error {
	cfgPath := filepath.Join(s.dir, configFileName)
	data, err := os.ReadFile(cfgPath)
	if errors.Is(err, os.ErrNotExist) {
		if err := s.writeConfigLocked(); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else {
		cfg := Default()
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			return fmt.Errorf("config.json: %w", err)
		}
		if err := cfg.Validate(); err != nil {
			return fmt.Errorf("config.json: %w", err)
		}
		s.cfg = cfg
	}

	camPath := filepath.Join(s.dir, camerasFileName)
	blob, err := os.ReadFile(camPath)
	if errors.Is(err, os.ErrNotExist) {
		s.cameras = nil
	} else if err != nil {
		return err
	} else {
		plain, err := s.sealer.Open(blob)
		if err != nil {
			return fmt.Errorf("%s: %w (восстановите файл из резервной копии)", camerasFileName, err)
		}
		var cams []Camera
		if err := json.Unmarshal(plain, &cams); err != nil {
			return fmt.Errorf("%s: %w", camerasFileName, err)
		}
		if err := validateCameras(cams); err != nil {
			return fmt.Errorf("%s: %w", camerasFileName, err)
		}
		s.cameras = cams
	}
	return nil
}

func (s *Store) Config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Store) SetConfig(cfg Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.cfg
	s.cfg = cfg
	if err := s.writeConfigLocked(); err != nil {
		s.cfg = old
		return err
	}
	return nil
}

func (s *Store) writeConfigLocked() error {
	data, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsutil.WriteFileKeepBackup(filepath.Join(s.dir, configFileName), data, 0o600)
}

func (s *Store) Cameras() []Camera {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Camera, len(s.cameras))
	for i := range s.cameras {
		out[i] = CloneCamera(s.cameras[i])
	}
	return out
}

func (s *Store) Camera(id string) (Camera, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.cameras {
		if s.cameras[i].ID == id {
			return CloneCamera(s.cameras[i]), true
		}
	}
	return Camera{}, false
}

func validateCameras(cams []Camera) error {
	seen := map[string]bool{}
	now := time.Now()
	for i := range cams {
		c := &cams[i]
		if seen[c.ID] {
			return fmt.Errorf("камера %s указана дважды", c.ID)
		}
		seen[c.ID] = true
		if err := NormalizeCamera(c, now); err != nil {
			return fmt.Errorf("камера %s: %w", c.ID, err)
		}
	}
	return nil
}

func (s *Store) SetCameras(cams []Camera) error {
	if err := validateCameras(cams); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.cameras
	s.cameras = cams
	if err := s.writeCamerasLocked(); err != nil {
		s.cameras = old
		return err
	}
	return nil
}

func (s *Store) writeCamerasLocked() error {
	plain, err := json.Marshal(s.cameras)
	if err != nil {
		return err
	}
	blob, err := s.sealer.Seal(plain)
	if err != nil {
		return err
	}
	return fsutil.WriteFileKeepBackup(filepath.Join(s.dir, camerasFileName), blob, 0o600)
}

// ReplaceAll atomically (best effort) replaces both config and cameras. It is
// used by backup restore; the caller must restart the service afterwards.
func (s *Store) ReplaceAll(cfg Config, cams []Camera) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := validateCameras(cams); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	oldCfg, oldCams := s.cfg, s.cameras
	s.cfg, s.cameras = cfg, cams
	if err := s.writeConfigLocked(); err != nil {
		s.cfg, s.cameras = oldCfg, oldCams
		return err
	}
	if err := s.writeCamerasLocked(); err != nil {
		s.cfg, s.cameras = oldCfg, oldCams
		_ = s.writeConfigLocked()
		return err
	}
	return nil
}

// StageReplace validates and writes new configuration and cameras to disk
// without changing the in-memory state. It is used by backup restore, where
// the running process must keep using the old configuration until restart.
func (s *Store) StageReplace(cfg Config, cams []Camera) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := validateCameras(cams); err != nil {
		return err
	}
	cfgData, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	cfgData = append(cfgData, '\n')
	plain, err := json.Marshal(cams)
	if err != nil {
		return err
	}
	blob, err := s.sealer.Seal(plain)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	oldCfg, _ := os.ReadFile(filepath.Join(s.dir, configFileName))
	oldCams, _ := os.ReadFile(filepath.Join(s.dir, camerasFileName))
	if err := fsutil.WriteFileKeepBackup(filepath.Join(s.dir, configFileName), cfgData, 0o600); err != nil {
		return err
	}
	if err := fsutil.WriteFileKeepBackup(filepath.Join(s.dir, camerasFileName), blob, 0o600); err != nil {
		if oldCfg != nil {
			_ = fsutil.WriteFileAtomic(filepath.Join(s.dir, configFileName), oldCfg, 0o600)
		}
		if oldCams != nil {
			_ = fsutil.WriteFileAtomic(filepath.Join(s.dir, camerasFileName), oldCams, 0o600)
		}
		return err
	}
	return nil
}

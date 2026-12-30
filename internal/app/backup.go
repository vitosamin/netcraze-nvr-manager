package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/auth"
	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/secret"
)

const backupKind = "netcraze-nvr-config"

type backupBundle struct {
	Kind       string          `json:"kind"`
	Version    int             `json:"version"`
	ExportedAt time.Time       `json:"exported_at"`
	AppVersion string          `json:"app_version"`
	Config     config.Config   `json:"config"`
	Cameras    []config.Camera `json:"cameras"`
	Users      []auth.User     `json:"users"`
}

// ExportBackup returns an AES-256-GCM encrypted JSON bundle. Camera passwords,
// user password hashes and the full configuration only exist inside the
// encrypted envelope; the passphrase is not stored anywhere.
func (a *App) ExportBackup(passphrase string) ([]byte, error) {
	b := backupBundle{
		Kind: backupKind, Version: 1, ExportedAt: time.Now(), AppVersion: a.Version,
		Config: a.Config(), Cameras: a.Cameras(), Users: a.Users.Raw(),
	}
	plain, err := json.Marshal(b)
	if err != nil {
		return nil, err
	}
	blob, err := secret.SealBackup(passphrase, plain, secret.BackupIterations)
	if err != nil {
		return nil, err
	}
	a.Logger.Info("создана зашифрованная резервная копия конфигурации (камер: %d, пользователей: %d)", len(b.Cameras), len(b.Users))
	return blob, nil
}

// RestoreBackup validates and stages configuration for the next start. The
// running process keeps its old settings so active recordings are not torn
// down in the middle of a request; the API tells the admin to restart.
func (a *App) RestoreBackup(passphrase string, blob []byte) error {
	plain, err := secret.OpenBackup(passphrase, blob)
	if err != nil {
		return err
	}
	var b backupBundle
	if err := json.Unmarshal(plain, &b); err != nil {
		return errors.New("резервная копия повреждена: не удалось разобрать JSON")
	}
	if b.Kind != backupKind || b.Version != 1 {
		return errors.New("неподдерживаемый формат резервной копии")
	}
	if err := b.Config.Validate(); err != nil {
		return fmt.Errorf("конфигурация в резервной копии некорректна: %w", err)
	}
	if err := config.ValidateCameras(b.Cameras); err != nil {
		return fmt.Errorf("камеры в резервной копии некорректны: %w", err)
	}
	if err := auth.ValidateUsers(b.Users); err != nil {
		return fmt.Errorf("пользователи в резервной копии некорректны: %w", err)
	}
	if b.Config.Live.Enabled {
		// Old backups still go through the same validation as fresh configs.
		// ValidateCameras above may have populated defaults; validate now too.
		if err := b.Config.Validate(); err != nil {
			return err
		}
	}
	if err := a.ConfigStore.StageReplace(b.Config, b.Cameras); err != nil {
		return err
	}
	if err := a.Users.StageReplace(b.Users); err != nil {
		return err
	}
	a.Logger.Warn("конфигурация из резервной копии записана; требуется перезапуск службы (камер: %d, пользователей: %d)", len(b.Cameras), len(b.Users))
	return nil
}

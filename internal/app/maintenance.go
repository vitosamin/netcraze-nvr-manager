package app

import (
	"context"
	"fmt"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/archive"
	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
)

func (a *App) maintenanceLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	nextRetention := time.Now().Add(2 * time.Second)
	nextEventsCleanup := time.Now().Add(time.Hour)
	nextStaleCheck := time.Now().Add(20 * time.Second)
	var lastStorageLog time.Time
	lastSync := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.archiveKick:
			if time.Since(lastSync) > time.Second {
				lastSync = time.Now()
				if err := a.Archive.Sync(false); err != nil {
					a.Logger.Warn("архив: обновление индекса: %v", err)
				}
			}
		case now := <-ticker.C:
			if time.Since(lastSync) >= 5*time.Second {
				lastSync = now
				if err := a.Archive.Sync(false); err != nil {
					a.Logger.Warn("архив: обновление индекса: %v", err)
				}
			}
			// Resource guard: stop only secondary live viewing. Recording and
			// maintenance keep running; network configuration is never touched.
			guarded := a.Monitor.Guard()
			if a.setGuardState(guarded) {
				if guarded {
					s := a.Monitor.Latest()
					a.Live.Suspend(fmt.Sprintf("CPU %.0f%%, память %.0f%%", s.CPUPercent, s.MemUsedPercent))
				} else {
					a.Live.Resume()
				}
			}
			if now.After(nextStaleCheck) {
				if closed := a.Events.CloseStale(now, 5*time.Minute); closed > 0 {
					a.Logger.Info("события: автоматически закрыто зависших: %d", closed)
				}
				nextStaleCheck = now.Add(30 * time.Second)
			}
			if now.After(nextRetention) {
				a.runRetention(now, &lastStorageLog)
				interval := time.Duration(a.Config().Storage.MaintenanceSeconds) * time.Second
				if interval < 5*time.Second {
					interval = 30 * time.Second
				}
				nextRetention = now.Add(interval)
			}
			if now.After(nextEventsCleanup) {
				maxRet := a.maxRetentionDays()
				if maxRet > 0 {
					cutoff := now.AddDate(0, 0, -maxRet)
					if _, err := a.Events.Cleanup(cutoff); err != nil {
						a.Logger.Warn("очистка событий: %v", err)
					}
				}
				nextEventsCleanup = now.Add(time.Hour)
			}
		}
	}
}

func (a *App) maxRetentionDays() int {
	max := 0
	for _, cam := range a.Cameras() {
		if cam.RetentionDays > max {
			max = cam.RetentionDays
		}
	}
	if max <= 0 {
		return 0
	}
	return max
}

func (a *App) runRetention(now time.Time, lastLog *time.Time) {
	cfg := a.Config()
	st := a.Storage.Check(true)
	if !st.Configured {
		return
	}
	if !st.Valid {
		if time.Since(*lastLog) > 10*time.Minute {
			*lastLog = now
			a.Logger.Warn("хранилище недоступно, запись остановлена: %s", st.Message)
		}
		return
	}
	if err := a.Archive.Sync(false); err != nil {
		a.Logger.Warn("архив перед очисткой: %v", err)
		return
	}
	cams := a.Cameras()
	policies := map[string]archive.Policy{}
	for _, cam := range cams {
		policies[cam.ID] = archive.Policy{
			RetentionDays: cam.RetentionDays,
			RecordMode:    cam.RecordMode,
			MotionPreSec:  cam.MotionPreSec,
			MotionPostSec: cam.MotionPostSec,
		}
	}
	res := a.Archive.EnforceAge(archive.RetentionOptions{
		Now:      now,
		Policies: policies,
		Default:  archive.Policy{RetentionDays: 30, RecordMode: config.RecordContinuous},
		Coverage: a.Events,
	})
	if res.Deleted > 0 {
		a.Logger.Info("архив: удалено сегментов по сроку хранения: %d, освобождено %.1f МиБ", res.Deleted, float64(res.FreedBytes)/(1<<20))
	}
	for _, e := range res.Errors {
		a.Logger.Warn("архив: удаление: %s", e)
	}
	// Re-read free space and enforce the explicit budget and free-space reserve
	// by evicting the oldest non-active segments.
	st = a.Storage.Check(true)
	if !st.Valid {
		return
	}
	budget := a.Archive.EnforceBudget(cfg.Storage.MaxBytes, st.FreeBytes, cfg.Storage.MinFreeBytes)
	if budget.Deleted > 0 {
		a.Logger.Warn("архив: аварийно удалено старых сегментов для свободного места/лимита: %d, освобождено %.1f МиБ", budget.Deleted, float64(budget.FreedBytes)/(1<<20))
	}
	for _, e := range budget.Errors {
		a.Logger.Warn("архив: удаление: %s", e)
	}
	st = a.Storage.Check(true)
	if st.Valid && st.LowSpace {
		if time.Since(*lastLog) > 5*time.Minute {
			*lastLog = now
			a.Logger.Error("хранилище: свободного места меньше резерва (%.1f МиБ < %.1f МиБ); запись приостановлена", float64(st.FreeBytes)/(1<<20), float64(st.MinFree)/(1<<20))
		}
	}
}

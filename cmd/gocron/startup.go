package main

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
)

func waitForLease(ctx context.Context, acquire func(context.Context) (*models.SchedulerLease, error), delay, maximum time.Duration) (*models.SchedulerLease, error) {
	for {
		attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
		lease, err := acquire(attempt)
		cancel()
		if err == nil || errors.Is(err, models.ErrSchedulerLeaseHeld) {
			return lease, err
		}
		log.Printf("Database not ready; retrying scheduler connection in %s. Check DB availability and configured credentials; do not reinstall.", delay)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		delay = min(2*delay, maximum)
	}
}

// A version marker is written only after installation created the admin.
// A partial install with only app.ini must still allow the install flow to resume.
func missingInstallLock() (bool, error) {
	if app.Installed.Load() {
		return false, nil
	}
	_, err := os.Stat(app.VersionFile)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(app.AppConfig); err != nil {
		return false, errors.New("existing installation missing app.ini; restore original configuration, do not reinstall")
	}
	return true, nil
}

func restoreInstallLock() error {
	if app.GetCurrentVersionId() <= 0 || app.Setting.NodeKeyStorageSecret == "" {
		return errors.New("restore original configuration and version before recovering install.lock")
	}
	for _, bean := range []any{&models.User{}, &models.Task{}, &models.TaskLog{}, &models.Host{}, &models.Setting{}} {
		ok, err := models.Db.IsTableExist(bean)
		if err != nil || !ok {
			return errors.New("existing installation schema unavailable; verify database and table prefix")
		}
	}
	ok, err := models.Db.Where("is_admin = ?", 1).Exist(&models.User{})
	if err != nil || !ok {
		return errors.New("no existing administrator confirmed; refusing automatic installation")
	}
	if err := app.CreateInstallLock(); err != nil {
		return err
	}
	app.Installed.Store(true)
	return nil
}

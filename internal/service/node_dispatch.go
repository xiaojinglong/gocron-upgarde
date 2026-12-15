package service

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"time"

	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/rpc/client"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
)

// DispatchNodeCommand is shared by manual connection checks and scheduled runs.
// Select the key on the actual verified TLS connection, without a trial execution.
func DispatchNodeCommand(ctx context.Context, host *models.Host, current []byte, req *pb.TaskRequest) (string, error) {
	id := int64(host.Id)
	encoded := base64.RawURLEncoding.EncodeToString(current)
	if host.StandalonePlatform == "" || host.NodeCertFingerprint == "" {
		// Existing, never-replaced standalone binaries predate certificate pinning.
		return client.ExecContextSigned(ctx, host.Name, host.Port, req, id, encoded)
	}
	keys := client.StandaloneKeys{CurrentKey: encoded, CurrentFingerprint: host.NodeCertFingerprint}
	if host.GraceUntil > time.Now().Unix() && app.Setting != nil {
		generation, secret := host.NodeKeyRotationGeneration, app.Setting.NodeKeyStorageSecret
		previous, key, err := models.LookupPreviousStandaloneTarget(int(id), generation, secret)
		if err == nil {
			defer clear(key)
			keys.PreviousKey = base64.RawURLEncoding.EncodeToString(key)
			keys.PreviousFingerprint = previous.PreviousNodeCertFingerprint
			keys.PreviousUntil = time.Unix(previous.GraceUntil, 0)
			keys.PreviousAllowed = func() bool {
				if ctx.Err() != nil {
					return false
				}
				_, live, err := models.LookupPreviousStandaloneTarget(int(id), generation, secret)
				defer clear(live)
				return err == nil && subtle.ConstantTimeCompare(key, live) == 1
			}
		}
	}
	return client.ExecContextStandalone(ctx, host.Name, host.Port, req, id, keys)
}

// Key selection enforces the deadline independently of the cleanup interval.
func startGraceCleanup(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if _, err := models.CleanupExpiredStandaloneGrace(); err != nil {
				logger.Warn("清理过期节点过渡密钥失败，将自动重试")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}

package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/go-xorm/xorm"
)

const (
	standalonePlatformColumn = "standalone_platform"
	nodeCertColumn           = "node_cert_fingerprint"
	previousNodeCertColumn   = "previous_node_cert_fingerprint"
	previousNodeKeyColumn    = "previous_node_key_ciphertext"
	graceUntilColumn         = "grace_until"
)

var (
	ErrStandaloneIdentityRequired = errors.New("standalone node requires a replacement executable")
	ErrNotStandaloneHost          = errors.New("host is not a standalone node")
	ErrStandaloneGraceActive      = errors.New("standalone node replacement grace period is active")
	ErrProgramAlreadyStandalone   = errors.New("host already uses a downloaded standalone program")
)

func (*Migration) EnsureStandaloneHostSchema(engine *xorm.Engine) error {
	for _, col := range []struct{ name, definition string }{
		{standalonePlatformColumn, "VARCHAR(16) NOT NULL DEFAULT ''"},
		{nodeCertColumn, "VARCHAR(64) NOT NULL DEFAULT ''"},
		{previousNodeCertColumn, "VARCHAR(64) NOT NULL DEFAULT ''"},
		{previousNodeKeyColumn, "VARCHAR(160) NOT NULL DEFAULT ''"},
		{graceUntilColumn, "BIGINT NOT NULL DEFAULT 0"},
	} {
		if err := addMigrationColumn(engine, &Host{}, col.name, col.definition); err != nil {
			return err
		}
	}
	return nil
}

// StandaloneHost captures the exact endpoint, platform and key epoch. Its
// private snapshot prevents callers from altering the replacement predicate.
type StandaloneHost struct {
	host Host
}

func GetStandaloneHost(id int) (*StandaloneHost, error) {
	host, err := findNodeKeyRotationHost(id)
	if err != nil {
		return nil, err
	}
	if host.StandalonePlatform == "" {
		return nil, ErrNotStandaloneHost
	}
	if host.PendingNodeKeyCiphertext != "" || host.NodeKeyRotationGeneration >= math.MaxInt64 {
		return nil, ErrHostNodeKeyRotationConflict
	}
	return &StandaloneHost{host: *host}, nil
}

func (s *StandaloneHost) Endpoint() (string, int, string) {
	return s.host.Name, s.host.Port, s.host.StandalonePlatform
}

// RegeneratableHost captures an ordinary node for one guarded conversion.
// A pending online rotation can only be superseded with immediate revocation.
type RegeneratableHost struct {
	host Host
}

func GetRegeneratableHost(id int) (*RegeneratableHost, error) {
	host, err := findNodeKeyRotationHost(id)
	if err != nil {
		return nil, err
	}
	if host.StandalonePlatform != "" {
		return nil, ErrProgramAlreadyStandalone
	}
	if host.NodeKeyRotationGeneration >= math.MaxInt64 {
		return nil, ErrHostNodeKeyRotationConflict
	}
	if host.GraceUntil > time.Now().Unix() {
		return nil, ErrStandaloneGraceActive
	}
	return &RegeneratableHost{host: *host}, nil
}

func (r *RegeneratableHost) Endpoint() (string, int) {
	return r.host.Name, r.host.Port
}

func (r *RegeneratableHost) RegenerateProgramWithGrace(ctx context.Context, secret string, key [nodeKeySize]byte, fingerprint, platform string, immediate bool, build func() error) error {
	return r.RegenerateProgramWithGraceAndProgram(ctx, secret, key, fingerprint, platform, immediate, build, nil)
}

func (r *RegeneratableHost) RegenerateProgramWithGraceAndProgram(ctx context.Context, secret string, key [nodeKeySize]byte, fingerprint, platform string, immediate bool, build func() error, save func(*xorm.Session, int64) error) error {
	if r.host.StandalonePlatform != "" {
		return ErrProgramAlreadyStandalone
	}
	if r.host.PendingNodeKeyCiphertext != "" && !immediate {
		return ErrHostNodeKeyRotationConflict
	}
	return replaceStandaloneProgram(ctx, r.host, secret, key, fingerprint, platform, immediate, build, save)
}

// ReplaceNodeKeyWithGrace builds outside a transaction. Start the hour only
// once packaging succeeds. Immediate reissuance discards both prior identities.
func (s *StandaloneHost) ReplaceNodeKeyWithGrace(ctx context.Context, secret string, key [nodeKeySize]byte, fingerprint string, immediate bool, build func() error) error {
	return s.ReplaceNodeKeyWithGraceAndProgram(ctx, secret, key, fingerprint, immediate, build, nil)
}

func (s *StandaloneHost) ReplaceNodeKeyWithGraceAndProgram(ctx context.Context, secret string, key [nodeKeySize]byte, fingerprint string, immediate bool, build func() error, save func(*xorm.Session, int64) error) error {
	if !immediate && s.host.GraceUntil > time.Now().Unix() {
		return ErrStandaloneGraceActive
	}
	return replaceStandaloneProgram(ctx, s.host, secret, key, fingerprint, s.host.StandalonePlatform, immediate, build, save)
}

func replaceStandaloneProgram(ctx context.Context, h Host, secret string, key [nodeKeySize]byte, fingerprint, platform string, immediate bool, build func() error, save func(*xorm.Session, int64) error) error {
	defer clear(key[:])
	if !immediate && h.GraceUntil > time.Now().Unix() {
		return ErrStandaloneGraceActive
	}
	if digest, err := hex.DecodeString(fingerprint); err != nil || len(digest) != sha256.Size || strings.ToLower(fingerprint) != fingerprint {
		return errors.New("invalid standalone certificate fingerprint")
	}
	switch platform {
	case "linux-amd64", "linux-arm64":
	default:
		return errors.New("invalid standalone platform")
	}
	aead, err := nodeKeyAEAD(secret)
	if err != nil {
		return err
	}
	envelope, err := sealNodeKey(h.Id, aead, key[:])
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := build(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	changes := clearedStandaloneGrace()
	changes[nodeKeyColumn] = envelope
	changes[nodeKeyGenerationColumn] = h.NodeKeyRotationGeneration + 1
	changes[nodeCertColumn] = fingerprint
	changes[standalonePlatformColumn] = platform
	changes[pendingNodeKeyColumn] = ""
	if !immediate && h.NodeKeyCiphertext != "" {
		changes[previousNodeKeyColumn] = h.NodeKeyCiphertext
		changes[previousNodeCertColumn] = h.NodeCertFingerprint
		changes[graceUntilColumn] = time.Now().Add(time.Hour).Unix()
	}
	_, err = Db.Transaction(func(session *xorm.Session) (interface{}, error) {
		affected, err := session.Table(&Host{}).ID(h.Id).
			Where("name = ? AND port = ? AND "+standalonePlatformColumn+" = ? AND "+
				nodeKeyColumn+" = ? AND "+nodeKeyGenerationColumn+" = ? AND "+pendingNodeKeyColumn+" = ? AND "+
				nodeCertColumn+" = ? AND "+graceUntilColumn+" = ?",
				h.Name, h.Port, h.StandalonePlatform, h.NodeKeyCiphertext, h.NodeKeyRotationGeneration, h.PendingNodeKeyCiphertext, h.NodeCertFingerprint, h.GraceUntil).
			Update(changes)
		if err := expectNodeKeyTransition(affected, err); err != nil {
			return nil, err
		}
		if save != nil {
			if err := save(session, h.NodeKeyRotationGeneration+1); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return err
}

// LookupPreviousStandaloneTarget rechecks the live generation and deadline
// independently of the cleanup timer. An empty previous pin means a legacy node.
func LookupPreviousStandaloneTarget(id int, generation int64, appSecret string) (*Host, []byte, error) {
	h, err := findNodeKeyRotationHost(id)
	if err != nil {
		return nil, nil, err
	}
	if h.StandalonePlatform == "" || generation <= 0 || generation != h.NodeKeyRotationGeneration || h.GraceUntil <= time.Now().Unix() {
		return nil, nil, ErrHostNodeKeyRotationConflict
	}
	key, err := openNodeKey(h.Id, appSecret, h.PreviousNodeKeyCiphertext)
	if err != nil {
		return nil, nil, err
	}
	h.omitNodeKeyEnvelopes()
	return h, key, nil
}

func clearedStandaloneGrace() map[string]any {
	return map[string]any{previousNodeKeyColumn: "", previousNodeCertColumn: "", graceUntilColumn: int64(0)}
}

func EndStandaloneGrace(id int, generation int64) error {
	if id < 1 || id > math.MaxInt16 {
		return ErrHostNodeNotFound
	}
	if generation <= 0 {
		return ErrHostNodeKeyRotationConflict
	}
	return expectNodeKeyTransition(Db.Table(&Host{}).ID(id).
		Where(standalonePlatformColumn+" <> '' AND "+nodeKeyGenerationColumn+" = ? AND "+graceUntilColumn+" > ?", generation, time.Now().Unix()).
		Update(clearedStandaloneGrace()))
}

func CleanupExpiredStandaloneGrace() (int64, error) {
	return Db.Table(&Host{}).
		Where(standalonePlatformColumn+" <> '' AND "+graceUntilColumn+" > 0 AND "+graceUntilColumn+" <= ?", time.Now().Unix()).
		Update(clearedStandaloneGrace())
}

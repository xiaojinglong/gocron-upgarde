package models

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"math"

	"github.com/go-xorm/xorm"
)

const (
	pendingNodeKeyColumn    = "pending_node_key_ciphertext"
	nodeKeyGenerationColumn = "node_key_rotation_generation"
)

var ErrHostNodeKeyRotationConflict = errors.New("RPC node key state changed or is already provisioned")

// EnsureNodeKeyRotationSchema is safe to rerun, including after a partial
// upgrade. Previously provisioned nodes start at generation zero.
func (*Migration) EnsureNodeKeyRotationSchema(engine *xorm.Engine) error {
	if err := addMigrationColumn(engine, &Host{}, pendingNodeKeyColumn, "VARCHAR(160) NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	return addMigrationColumn(engine, &Host{}, nodeKeyGenerationColumn, "BIGINT NOT NULL DEFAULT 0")
}

// HostNodeKeyRotation is a snapshot of an in-progress rotation. Callers must
// clear the decoded key buffers after use and must not return them to users.
type HostNodeKeyRotation struct {
	Host       *Host  `json:"-"`
	Generation int64  `json:"-"`
	ActiveKey  []byte `json:"-"`
	NextKey    []byte `json:"-"`
	Promoted   bool   `json:"-"`

	hostID                          int16
	activeEnvelope, pendingEnvelope string
}

// BeginHostNodeKeyRotation creates one durable next key or resumes the existing
// one. No prepare RPC should be sent before this call succeeds.
func BeginHostNodeKeyRotation(id int, appSecret string) (*HostNodeKeyRotation, error) {
	host, err := findNodeKeyRotationHost(id)
	if err != nil {
		return nil, err
	}
	if host.StandalonePlatform != "" {
		return nil, ErrStandaloneIdentityRequired
	}
	active, err := openNodeKey(host.Id, appSecret, host.NodeKeyCiphertext)
	if err != nil {
		return nil, err
	}
	if host.PendingNodeKeyCiphertext == "" {
		clear(active)
		if host.NodeKeyRotationGeneration == math.MaxInt64 {
			return nil, ErrHostNodeKeyRotationConflict
		}
		generation := host.NodeKeyRotationGeneration + 1
		if err := stageHostNodeKey(host, appSecret); err != nil && !errors.Is(err, ErrHostNodeKeyRotationConflict) {
			return nil, err
		}
		// Read the durable winner and its now-frozen endpoint. If another
		// worker already finished this generation, never start another one
		// on behalf of the same request.
		host, err = findNodeKeyRotationHost(id)
		if err != nil {
			return nil, err
		}
		if host.NodeKeyRotationGeneration != generation || host.PendingNodeKeyCiphertext == "" {
			return nil, ErrHostNodeKeyRotationConflict
		}
		active, err = openNodeKey(host.Id, appSecret, host.NodeKeyCiphertext)
		if err != nil {
			return nil, err
		}
	}
	next, err := openNodeKey(host.Id, appSecret, host.PendingNodeKeyCiphertext)
	if err != nil {
		clear(active)
		return nil, err
	}
	state := &HostNodeKeyRotation{
		Host: host, Generation: host.NodeKeyRotationGeneration, ActiveKey: active, NextKey: next,
		Promoted: host.NodeKeyCiphertext == host.PendingNodeKeyCiphertext,
		hostID:   host.Id, activeEnvelope: host.NodeKeyCiphertext, pendingEnvelope: host.PendingNodeKeyCiphertext,
	}
	host.NodeKeyCiphertext, host.PendingNodeKeyCiphertext = "", ""
	host.HasNodeKey, host.HasPendingNodeKeyRotation = true, true
	return state, nil
}

func stageHostNodeKey(host *Host, appSecret string) error {
	aead, err := nodeKeyAEAD(appSecret)
	if err != nil {
		return err
	}
	var next [nodeKeySize]byte
	defer clear(next[:])
	if _, err := rand.Read(next[:]); err != nil {
		return err
	}
	envelope, err := sealNodeKey(host.Id, aead, next[:])
	if err != nil {
		return err
	}
	return expectNodeKeyTransition(Db.Table(&Host{}).ID(host.Id).
		Where(nodeKeyGenerationColumn+" = ? AND "+nodeKeyColumn+" = ? AND "+pendingNodeKeyColumn+" = '' AND "+standalonePlatformColumn+" = ''",
			host.NodeKeyRotationGeneration, host.NodeKeyCiphertext).
		Update(map[string]any{pendingNodeKeyColumn: envelope, nodeKeyGenerationColumn: host.NodeKeyRotationGeneration + 1}))
}

// Promote switches new scheduler RPCs to the staged key. The caller must first
// get confirmation that the node durably accepts both keys. Concurrent or
// stale callers must re-read state on conflict; never send commit on conflict.
func (r *HostNodeKeyRotation) Promote() error {
	if r.pendingEnvelope == "" || r.activeEnvelope == r.pendingEnvelope {
		return ErrHostNodeKeyRotationConflict
	}
	return expectNodeKeyTransition(r.matchPending(r.activeEnvelope).
		Update(map[string]any{nodeKeyColumn: r.pendingEnvelope}))
}

// Finish removes the staged envelope after the node confirms commit using the
// new credential. The same state returned before Promote can also Finish.
func (r *HostNodeKeyRotation) Finish() error {
	if r.pendingEnvelope == "" {
		return ErrHostNodeKeyRotationConflict
	}
	return expectNodeKeyTransition(r.matchPending(r.pendingEnvelope).
		Update(map[string]any{pendingNodeKeyColumn: ""}))
}

func (r *HostNodeKeyRotation) matchPending(active string) *xorm.Session {
	return Db.Table(&Host{}).ID(r.hostID).
		Where(nodeKeyGenerationColumn+" = ? AND "+nodeKeyColumn+" = ? AND "+pendingNodeKeyColumn+" = ?",
			r.Generation, active, r.pendingEnvelope)
}

func expectNodeKeyTransition(affected int64, err error) error {
	if err != nil {
		return err
	}
	if affected != 1 {
		return ErrHostNodeKeyRotationConflict
	}
	return nil
}

func findNodeKeyRotationHost(id int) (*Host, error) {
	if id < 1 || id > math.MaxInt16 {
		return nil, ErrHostNodeNotFound
	}
	host := &Host{}
	found, err := Db.ID(id).Get(host)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrHostNodeNotFound
	}
	return host, nil
}

// ProvisionHostNodeKey issues the initial credential for a legacy host without
// overwriting an existing key or an in-flight rotation.
func ProvisionHostNodeKey(id int, appSecret string) (string, error) {
	host, err := findNodeKeyRotationHost(id)
	if err != nil {
		return "", err
	}
	if host.StandalonePlatform != "" {
		return "", ErrStandaloneIdentityRequired
	}
	if host.NodeKeyCiphertext != "" || host.PendingNodeKeyCiphertext != "" || host.NodeKeyRotationGeneration != 0 {
		return "", ErrHostNodeKeyRotationConflict
	}
	aead, err := nodeKeyAEAD(appSecret)
	if err != nil {
		return "", err
	}
	var key [nodeKeySize]byte
	defer clear(key[:])
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	envelope, err := sealNodeKey(host.Id, aead, key[:])
	if err != nil {
		return "", err
	}
	err = expectNodeKeyTransition(Db.Table(&Host{}).ID(id).
		Where(nodeKeyColumn + " = '' AND " + pendingNodeKeyColumn + " = '' AND " + nodeKeyGenerationColumn + " = 0 AND " + standalonePlatformColumn + " = ''").
		Update(map[string]any{nodeKeyColumn: envelope}))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(key[:]), nil
}

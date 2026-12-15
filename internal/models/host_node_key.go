package models

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"math"
	"strings"

	"github.com/go-xorm/xorm"
)

const (
	nodeKeySize          = 32
	nodeKeyColumn        = "node_key_ciphertext"
	nodeKeyStorageDomain = "gocron/node-key-at-rest/v1"
)

var (
	ErrHostNodeNotFound          = errors.New("RPC node not found")
	ErrHostNodeKeyUnprovisioned  = errors.New("RPC node signing key not provisioned")
	ErrNodeKeyStorageUnavailable = errors.New("RPC node key storage requires a persistent auth_secret")
	errNodeKeyUnreadable         = errors.New("RPC node signing key cannot be decrypted")
)

// EnsureNodeKeySchema leaves existing nodes unprovisioned until an administrator
// explicitly issues a key; it does not invent a shared legacy credential.
func (*Migration) EnsureNodeKeySchema(engine *xorm.Engine) error {
	return addMigrationColumn(engine, &Host{}, nodeKeyColumn, "VARCHAR(160) NOT NULL DEFAULT ''")
}

// CreateWithNodeKey commits host creation and key persistence together. The
// encoded key is only returned after the transaction commits successfully.
func (host *Host) CreateWithNodeKey(appSecret string) (string, error) {
	var key [nodeKeySize]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	defer clear(key[:])
	if err := host.CreateWithPreparedNodeKey(appSecret, key, nil); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(key[:]), nil
}

// CreateWithPreparedNodeKey persists an already generated key. When provided,
// beforeCommit completes packaging with the assigned ID; its error rolls back
// the node and encrypted key together. It must not write the HTTP response.
func (host *Host) CreateWithPreparedNodeKey(appSecret string, key [nodeKeySize]byte, beforeCommit func(int16) error) error {
	return host.createWithPreparedNodeKey(appSecret, key, func(id int16, _ *xorm.Session) error {
		if beforeCommit == nil {
			return nil
		}
		return beforeCommit(id)
	})
}

// CreateWithPreparedNodeKeyWithSession is the transactional form used when a
// generated attachment must be recorded in the same commit as the node.
func (host *Host) CreateWithPreparedNodeKeyWithSession(appSecret string, key [nodeKeySize]byte, beforeCommit func(int16, *xorm.Session) error) error {
	return host.createWithPreparedNodeKey(appSecret, key, beforeCommit)
}

func (host *Host) createWithPreparedNodeKey(appSecret string, key [nodeKeySize]byte, beforeCommit func(int16, *xorm.Session) error) error {
	defer clear(key[:])
	aead, err := nodeKeyAEAD(appSecret)
	if err != nil {
		return err
	}
	newHost := *host
	newHost.Id, newHost.NodeKeyCiphertext = 0, ""
	_, err = Db.Transaction(func(session *xorm.Session) (interface{}, error) {
		if _, err := session.Insert(&newHost); err != nil {
			return nil, err
		}
		if err := writeHostNodeKey(session, newHost.Id, aead, key[:]); err != nil {
			return nil, err
		}
		if beforeCommit != nil {
			return nil, beforeCommit(newHost.Id, session)
		}
		return nil, nil
	})
	if err != nil {
		return err
	}
	host.Id, host.HasNodeKey = newHost.Id, true
	return nil
}

// RotateHostNodeKey is an offline replacement for trusted local reconciliation
// of hosts that have never started an online rotation. Use the online rotation
// workflow for provisioned remote nodes and ProvisionHostNodeKey for first use.
func RotateHostNodeKey(id int, appSecret string) (string, error) {
	if id < 1 || id > math.MaxInt16 {
		return "", ErrHostNodeNotFound
	}
	aead, err := nodeKeyAEAD(appSecret)
	if err != nil {
		return "", err
	}
	var key [nodeKeySize]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	defer clear(key[:])
	envelope, err := sealNodeKey(int16(id), aead, key[:])
	if err != nil {
		return "", err
	}
	n, err := Db.Table(&Host{}).ID(id).
		Where(pendingNodeKeyColumn + " = '' AND " + nodeKeyGenerationColumn + " = 0 AND " + standalonePlatformColumn + " = ''").
		Update(map[string]any{nodeKeyColumn: envelope})
	if err != nil {
		return "", err
	}
	if n != 1 {
		host, err := findNodeKeyRotationHost(id)
		if err != nil {
			return "", err
		}
		if host.StandalonePlatform != "" {
			return "", ErrStandaloneIdentityRequired
		}
		return "", ErrHostNodeKeyRotationConflict
	}
	return base64.RawURLEncoding.EncodeToString(key[:]), nil
}

// LookupHostNodeTarget reads the destination and credential in one database
// read. Do not cache the result: rotation and deletion must affect new calls.
func LookupHostNodeTarget(id int, appSecret string) (*Host, []byte, error) {
	if id < 1 || id > math.MaxInt16 {
		return nil, nil, ErrHostNodeNotFound
	}
	host := new(Host)
	found, err := Db.ID(id).Get(host)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, nil, ErrHostNodeNotFound
	}
	key, err := openNodeKey(host.Id, appSecret, host.NodeKeyCiphertext)
	if err != nil {
		return nil, nil, err
	}
	host.omitNodeKeyEnvelopes()
	return host, key, nil
}

func (host *Host) omitNodeKeyEnvelopes() {
	host.HasNodeKey = host.NodeKeyCiphertext != ""
	host.HasPendingNodeKeyRotation = host.PendingNodeKeyCiphertext != ""
	host.NodeKeyCiphertext, host.PendingNodeKeyCiphertext, host.PreviousNodeKeyCiphertext = "", "", ""
}

func writeHostNodeKey(session xorm.Interface, id int16, aead cipher.AEAD, key []byte) error {
	if id < 1 {
		return ErrHostNodeNotFound
	}
	ciphertext, err := sealNodeKey(id, aead, key)
	if err != nil {
		return err
	}
	n, err := session.ID(id).Cols(nodeKeyColumn).Update(&Host{NodeKeyCiphertext: ciphertext})
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrHostNodeNotFound
	}
	return nil
}

func nodeKeyAEAD(appSecret string) (cipher.AEAD, error) {
	if strings.TrimSpace(appSecret) == "" {
		return nil, ErrNodeKeyStorageUnavailable
	}
	mac := hmac.New(sha256.New, []byte(appSecret))
	mac.Write([]byte(nodeKeyStorageDomain))
	derived := mac.Sum(nil)
	defer clear(derived)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func nodeKeyAAD(id int16) []byte {
	return binary.BigEndian.AppendUint16([]byte(nodeKeyStorageDomain), uint16(id))
}

func sealNodeKey(id int16, aead cipher.AEAD, key []byte) (string, error) {
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ciphertext := aead.Seal(nonce, nonce, key, nodeKeyAAD(id))
	return base64.RawURLEncoding.EncodeToString(ciphertext), nil
}

func openNodeKey(id int16, appSecret, envelope string) ([]byte, error) {
	if envelope == "" {
		return nil, ErrHostNodeKeyUnprovisioned
	}
	aead, err := nodeKeyAEAD(appSecret)
	if err != nil {
		return nil, err
	}
	ciphertext, err := base64.RawURLEncoding.Strict().DecodeString(envelope)
	nonceSize := aead.NonceSize()
	if err != nil || len(ciphertext) != nonceSize+nodeKeySize+aead.Overhead() {
		return nil, errNodeKeyUnreadable
	}
	key, err := aead.Open(nil, ciphertext[:nonceSize], ciphertext[nonceSize:], nodeKeyAAD(id))
	if err != nil {
		return nil, errNodeKeyUnreadable
	}
	return key, nil
}

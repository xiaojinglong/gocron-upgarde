package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type RotationAction string

const (
	PrepareRotation     RotationAction = "/gocron.NodeKeyRotation/Prepare"
	CommitRotation      RotationAction = "/gocron.NodeKeyRotation/Commit"
	rotationHeader                     = "gocron-node-key-rotation-auth"
	rotationPayloadSize                = 8 + keySize
)

// EncodeRotationPayload binds the next generation to the key. Prepare carries
// the raw key, while Commit carries only its SHA-256 identifier.
func EncodeRotationPayload(action RotationAction, generation int64, nextKey string) ([]byte, error) {
	if generation <= 0 || (action != PrepareRotation && action != CommitRotation) {
		return nil, errors.New("invalid node key rotation request")
	}
	key, err := decodeCommandKey(nextKey)
	if err != nil {
		return nil, err
	}
	if action == CommitRotation {
		key = sha256.Sum256(key[:])
	}
	payload := make([]byte, rotationPayloadSize)
	binary.BigEndian.PutUint64(payload[:8], uint64(generation))
	copy(payload[8:], key[:])
	return payload, nil
}

func WithSignedRotation(ctx context.Context, action RotationAction, payload []byte, nodeID int64, signer string) (context.Context, error) {
	return withSignedRotation(ctx, action, payload, nodeID, signer, time.Now())
}

func withSignedRotation(ctx context.Context, action RotationAction, payload []byte, nodeID int64, signer string, now time.Time) (context.Context, error) {
	if nodeID <= 0 || !validRotationPayload(action, payload) {
		return nil, errors.New("invalid node key rotation request")
	}
	value, err := signEnvelope(nodeID, signer, now, func(key [keySize]byte, header []byte) []byte {
		return rotationMAC(action, key, header, payload)
	})
	if err != nil {
		return nil, err
	}
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set(rotationHeader, value)
	return metadata.NewOutgoingContext(ctx, md), nil
}

func validRotationPayload(action RotationAction, payload []byte) bool {
	return (action == PrepareRotation || action == CommitRotation) && len(payload) == rotationPayloadSize &&
		int64(binary.BigEndian.Uint64(payload[:8])) > 0
}

func rotationMAC(action RotationAction, key [keySize]byte, header, payload []byte) []byte {
	mac := hmac.New(sha256.New, key[:])
	_, _ = io.WriteString(mac, "gocron:node-key-rotation:hmac-sha256:v1\x00")
	_, _ = io.WriteString(mac, string(action))
	_, _ = io.WriteString(mac, "\x00")
	_, _ = mac.Write(header)
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}

// Rotate authenticates, consumes the nonce, and persists a state transition.
// The RPC handler must require verified mutual TLS before calling this method.
func (v *CommandVerifier) Rotate(ctx context.Context, action RotationAction, payload []byte) error {
	if v == nil || v.now == nil || !validRotationPayload(action, payload) {
		return status.Error(codes.InvalidArgument, "invalid node key rotation request")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.rotation.path == "" {
		return status.Error(codes.FailedPrecondition, "online node key rotation is not configured")
	}
	generation := int64(binary.BigEndian.Uint64(payload[:8]))
	var target [keySize]byte
	copy(target[:], payload[8:])
	signer := v.key
	if action == CommitRotation {
		if generation != v.rotation.generation {
			if !v.rotation.staged || generation != v.rotation.generation+1 {
				return errRotationUnauthorized
			}
			signer = v.rotation.next
		}
		fingerprint := sha256.Sum256(signer[:])
		if !hmac.Equal(target[:], fingerprint[:]) {
			return errRotationUnauthorized
		}
	}
	if err := v.verifyEnvelopeLocked(ctx, rotationHeader, func(header, tag []byte) bool {
		return hmac.Equal(tag, rotationMAC(action, signer, header, payload))
	}); err != nil {
		if status.Code(err) == codes.Unauthenticated {
			return errRotationUnauthorized
		}
		return err
	}
	if err := ctx.Err(); err != nil {
		return status.FromContextError(err).Err()
	}
	if v.rotation.unsynced {
		if err := syncRotationDirectory(v.rotation.path); err != nil {
			return errRotationPersistence
		}
		v.rotation.unsynced = false
	}
	state := v.rotation
	if action == PrepareRotation {
		if state.generation == math.MaxInt64 || generation != state.generation+1 || hmac.Equal(target[:], v.key[:]) {
			return status.Error(codes.FailedPrecondition, "invalid next node key generation or key")
		}
		if state.staged {
			if hmac.Equal(target[:], state.next[:]) {
				return nil
			}
			return status.Error(codes.FailedPrecondition, "different node key rotation already staged")
		}
		state.staged, state.next = true, target
	} else {
		if generation == state.generation {
			return nil // Retry of a committed rotation; leave any newer stage intact.
		}
		state.generation, state.staged, state.next = generation, false, [keySize]byte{}
	}
	renamed, err := persistRotationState(v.nodeID, signer, state)
	if renamed {
		// Once renamed, memory and disk must agree even if directory syncing
		// fails. A later retry must confirm durability before replying OK.
		state.unsynced = err != nil
		v.key, v.rotation = signer, state
	}
	if err != nil {
		return errRotationPersistence
	}
	return nil
}

var (
	errRotationUnauthorized = status.Error(codes.Unauthenticated, "invalid node key rotation credentials")
	errRotationPersistence  = status.Error(codes.Unavailable, "could not persist node key rotation state")
)

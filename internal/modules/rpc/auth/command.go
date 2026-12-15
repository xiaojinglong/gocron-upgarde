package auth

import (
	"container/heap"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"sync"
	"time"

	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	commandHeader  = "gocron-command-auth"
	commandDomain  = "gocron:rpc.Task/Run:hmac-sha256:v1\x00"
	commandVersion = 1
	commandTTL     = 60 * time.Second
	keySize        = 32
	nonceSize      = 16
	headerSize     = 1 + 3*8 + nonceSize
	credentialSize = headerSize + sha256.Size
	replayCapacity = 16 * 1024
)

var errUnauthorized = status.Error(codes.Unauthenticated, "invalid node command credentials")

func decodeCommandKey(value string) ([keySize]byte, error) {
	var key [keySize]byte
	if len(value) != base64.RawURLEncoding.EncodedLen(len(key)) {
		return key, errors.New("node command key must be 32 bytes encoded as unpadded base64url")
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(value)
	if err != nil || len(decoded) != len(key) {
		return key, errors.New("node command key must be 32 bytes encoded as unpadded base64url")
	}
	copy(key[:], decoded)
	return key, nil
}

func validRequest(req *pb.TaskRequest) bool {
	return req != nil && req.GetId() > 0 && req.GetTimeout() > 0 && req.GetTimeout() <= 86400
}

// WithSignedCommand attaches credentials to the exact request to be sent.
func WithSignedCommand(ctx context.Context, req *pb.TaskRequest, nodeID int64, key string) (context.Context, error) {
	value, err := signCommand(req, nodeID, key, time.Now())
	if err != nil {
		return nil, err
	}
	// Replace any previously attached command envelope without discarding unrelated metadata.
	md, _ := metadata.FromOutgoingContext(ctx)
	md = md.Copy()
	md.Set(commandHeader, value)
	return metadata.NewOutgoingContext(ctx, md), nil
}

func signCommand(req *pb.TaskRequest, nodeID int64, value string, now time.Time) (string, error) {
	if nodeID <= 0 || !validRequest(req) {
		return "", errors.New("invalid node ID, execution ID, or command timeout")
	}
	return signEnvelope(nodeID, value, now, func(key [keySize]byte, header []byte) []byte {
		return commandMAC(key, header, req)
	})
}

func signEnvelope(nodeID int64, value string, now time.Time, mac func([keySize]byte, []byte) []byte) (string, error) {
	key, err := decodeCommandKey(value)
	if err != nil {
		return "", err
	}
	issued := now.UnixNano()
	if issued <= 0 || issued > math.MaxInt64-int64(commandTTL) {
		return "", errors.New("invalid command signing clock")
	}
	var envelope [credentialSize]byte
	envelope[0] = commandVersion
	binary.BigEndian.PutUint64(envelope[1:9], uint64(nodeID))
	binary.BigEndian.PutUint64(envelope[9:17], uint64(issued))
	binary.BigEndian.PutUint64(envelope[17:25], uint64(issued+int64(commandTTL)))
	if _, err := rand.Read(envelope[25:headerSize]); err != nil {
		return "", errors.New("could not generate command nonce")
	}
	copy(envelope[headerSize:], mac(key, envelope[:headerSize]))
	return base64.RawURLEncoding.EncodeToString(envelope[:]), nil
}

func commandMAC(key [keySize]byte, header []byte, req *pb.TaskRequest) []byte {
	// Fixed-width envelope, execution ID and timeout, then a length-prefixed raw command.
	mac := hmac.New(sha256.New, key[:])
	_, _ = io.WriteString(mac, commandDomain)
	_, _ = mac.Write(header)
	var payloadFields [20]byte
	binary.BigEndian.PutUint64(payloadFields[0:8], uint64(req.GetId()))
	binary.BigEndian.PutUint32(payloadFields[8:12], uint32(req.GetTimeout()))
	binary.BigEndian.PutUint64(payloadFields[12:20], uint64(len(req.GetCommand())))
	_, _ = mac.Write(payloadFields[:])
	_, _ = io.WriteString(mac, req.GetCommand())
	return mac.Sum(nil)
}

// CommandVerifier is independent for each node and must be shared by all its RPC handlers.
type CommandVerifier struct {
	nodeID   int64
	now      func() time.Time
	readyAt  time.Time
	capacity int

	mu        sync.Mutex
	key       [keySize]byte
	rotation  rotationState
	highWater int64
	nonces    map[[nonceSize]byte]struct{}
	expiries  nonceHeap
}

// NewCommandVerifier starts a full credential-lifetime quarantine. A previous
// process cannot have accepted an unexpired credential after the quarantine,
// provided the host wall clock does not move backwards across restarts.
func NewCommandVerifier(nodeID int64, key string) (*CommandVerifier, error) {
	return newCommandVerifier(nodeID, key, replayCapacity, time.Now)
}

func newCommandVerifier(nodeID int64, value string, capacity int, now func() time.Time) (*CommandVerifier, error) {
	if nodeID <= 0 || capacity <= 0 {
		return nil, errors.New("invalid node command verifier configuration")
	}
	key, err := decodeCommandKey(value)
	if err != nil {
		return nil, err
	}
	start := now()
	return &CommandVerifier{
		nodeID: nodeID, key: key, now: now, readyAt: start.Add(commandTTL), capacity: capacity,
		highWater: start.UnixNano(), nonces: make(map[[nonceSize]byte]struct{}),
	}, nil
}

// Verify authenticates and atomically consumes the nonce before any side effects.
func (v *CommandVerifier) Verify(ctx context.Context, req *pb.TaskRequest) error {
	if v == nil || v.now == nil || !validRequest(req) {
		return errUnauthorized
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.verifyEnvelopeLocked(ctx, commandHeader, func(header, tag []byte) bool {
		active := hmac.Equal(tag, commandMAC(v.key, header, req))
		if v.rotation.staged {
			staged := hmac.Equal(tag, commandMAC(v.rotation.next, header, req))
			return active || staged
		}
		return active
	})
}

// verifyEnvelopeLocked validates and consumes an envelope under the same lock
// protecting the keys, so no call can newly authenticate with a retired key.
func (v *CommandVerifier) verifyEnvelopeLocked(ctx context.Context, field string, validMAC func(header, tag []byte) bool) error {
	values := metadata.ValueFromIncomingContext(ctx, field)
	if len(values) != 1 || len(values[0]) != base64.RawURLEncoding.EncodedLen(credentialSize) {
		return errUnauthorized
	}
	envelope, err := base64.RawURLEncoding.Strict().DecodeString(values[0])
	if err != nil || len(envelope) != credentialSize || envelope[0] != commandVersion ||
		binary.BigEndian.Uint64(envelope[1:9]) != uint64(v.nodeID) {
		return errUnauthorized
	}
	issued := int64(binary.BigEndian.Uint64(envelope[9:17]))
	expires := int64(binary.BigEndian.Uint64(envelope[17:25]))
	if issued <= 0 || issued > math.MaxInt64-int64(commandTTL) || expires != issued+int64(commandTTL) ||
		!validMAC(envelope[:headerSize], envelope[headerSize:]) {
		return errUnauthorized
	}
	var nonce [nonceSize]byte
	copy(nonce[:], envelope[25:headerSize])

	now := v.now()
	wall := now.UnixNano()
	if now.Before(v.readyAt) || wall < v.readyAt.UnixNano() {
		return status.Error(codes.Unavailable, "node command authentication warming up")
	}
	// Within a process, a backwards wall-clock step must not make expired
	// envelopes valid again after pruning their cache entries.
	if wall < v.highWater {
		return status.Error(codes.Unavailable, "node command authentication clock moved backwards")
	}
	v.highWater = wall
	if wall < issued || wall >= expires {
		return errUnauthorized
	}
	for len(v.expiries) > 0 && v.expiries[0].expires <= wall {
		delete(v.nonces, heap.Pop(&v.expiries).(nonceExpiry).nonce)
	}
	if _, exists := v.nonces[nonce]; exists {
		return errUnauthorized
	}
	if len(v.nonces) >= v.capacity {
		return status.Error(codes.ResourceExhausted, "node command replay cache full")
	}
	v.nonces[nonce] = struct{}{}
	heap.Push(&v.expiries, nonceExpiry{expires: expires, nonce: nonce})
	return nil
}

type nonceExpiry struct {
	expires int64
	nonce   [nonceSize]byte
}

type nonceHeap []nonceExpiry

func (h nonceHeap) Len() int           { return len(h) }
func (h nonceHeap) Less(i, j int) bool { return h[i].expires < h[j].expires }
func (h nonceHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *nonceHeap) Push(value any)    { *h = append(*h, value.(nonceExpiry)) }
func (h *nonceHeap) Pop() any {
	last := len(*h) - 1
	value := (*h)[last]
	*h = (*h)[:last]
	return value
}

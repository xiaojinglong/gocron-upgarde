package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
)

// StandaloneKeys binds command keys to lowercase SHA-256 fingerprints of DER
// leaf certificates. Only a legacy previous identity may lack a fingerprint.
type StandaloneKeys struct {
	CurrentKey, CurrentFingerprint   string
	PreviousKey, PreviousFingerprint string
	PreviousUntil                    time.Time
	// PreviousAllowed optionally rechecks revocation after the connection is ready.
	PreviousAllowed func() bool
}

type standaloneCommand struct {
	req    *pb.TaskRequest
	nodeID int64
	keys   StandaloneKeys
}

// WithStandaloneCommand removes stale command envelopes. Signing must wait for
// gRPC to choose the actual transport, which may be an existing pooled one.
func WithStandaloneCommand(ctx context.Context, req *pb.TaskRequest, nodeID int64, keys StandaloneKeys) (context.Context, credentials.PerRPCCredentials) {
	md, _ := metadata.FromOutgoingContext(ctx)
	md.Delete(commandHeader)
	return metadata.NewOutgoingContext(ctx, md), &standaloneCommand{req: req, nodeID: nodeID, keys: keys}
}

func (*standaloneCommand) RequireTransportSecurity() bool { return true }

func (c *standaloneCommand) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	info, ok := credentials.RequestInfoFromContext(ctx)
	if !ok || info.Method != "/rpc.Task/Run" {
		return nil, errUnauthorized
	}
	tlsInfo, ok := info.AuthInfo.(credentials.TLSInfo)
	if !ok || len(tlsInfo.State.VerifiedChains) == 0 || len(tlsInfo.State.VerifiedChains[0]) == 0 {
		return nil, errUnauthorized
	}
	digest := sha256.Sum256(tlsInfo.State.VerifiedChains[0][0].Raw)
	peer := hex.EncodeToString(digest[:])
	keys := c.keys
	key := keys.CurrentKey
	now := time.Now()
	if peer != keys.CurrentFingerprint {
		// Never treat a malformed current pin as evidence for the legacy fallback.
		pin, err := hex.DecodeString(keys.CurrentFingerprint)
		if err != nil || len(pin) != sha256.Size || hex.EncodeToString(pin) != keys.CurrentFingerprint ||
			keys.PreviousKey == "" || !now.Before(keys.PreviousUntil) ||
			(keys.PreviousFingerprint != "" && peer != keys.PreviousFingerprint) {
			return nil, errUnauthorized
		}
		if keys.PreviousAllowed != nil && !keys.PreviousAllowed() {
			return nil, errUnauthorized
		}
		now = time.Now()
		if !now.Before(keys.PreviousUntil) {
			return nil, errUnauthorized
		}
		key = keys.PreviousKey
	}
	value, err := signCommand(c.req, c.nodeID, key, now)
	if err != nil {
		return nil, err
	}
	return map[string]string{commandHeader: value}, nil
}

package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func rotationTestKey(value byte) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{value}, 32))
}

func TestRotationPersistsOverlapAndRetirementAcrossRetries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires durable Unix sidecar storage")
	}
	path := filepath.Join(t.TempDir(), "state")
	now := time.Unix(1000, 0)
	newVerifier := func() *CommandVerifier {
		v, err := newRotatingCommandVerifier(7, testKey, path, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		now = now.Add(commandTTL)
		return v
	}
	v := newVerifier()
	next, later := rotationTestKey(1), rotationTestKey(2)
	rotate := func(action RotationAction, generation int64, key, signer string, code codes.Code) {
		t.Helper()
		payload, err := EncodeRotationPayload(action, generation, key)
		if err != nil {
			t.Fatal(err)
		}
		ctx, err := withSignedRotation(context.Background(), action, payload, 7, signer, now)
		if err != nil {
			t.Fatal(err)
		}
		md, _ := metadata.FromOutgoingContext(ctx)
		if got := status.Code(v.Rotate(metadata.NewIncomingContext(context.Background(), md), action, payload)); got != code {
			t.Fatalf("action = %v, generation = %v: got %v, want %v", action, generation, got, code)
		}
	}
	run := func(signer string, code codes.Code) {
		t.Helper()
		req := &pb.TaskRequest{Id: 3, Timeout: 10}
		if got := status.Code(v.Verify(testSignedRequest(t, now, 7, signer, req), req)); got != code {
			t.Fatalf("signed command got %v, want %v", got, code)
		}
	}

	rotate(PrepareRotation, 2, next, testKey, codes.FailedPrecondition)
	rotate(PrepareRotation, 1, next, testKey, codes.OK) // Forget the successful reply.
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("expected private sidecar: %v", err)
	}
	v = newVerifier()
	rotate(PrepareRotation, 1, next, testKey, codes.OK)
	rotate(PrepareRotation, 1, later, testKey, codes.FailedPrecondition)
	rotate(PrepareRotation, 1, later, next, codes.Unauthenticated)
	rotate(CommitRotation, 1, next, testKey, codes.Unauthenticated)
	run(testKey, codes.OK)
	run(next, codes.OK)
	rotate(CommitRotation, 1, next, next, codes.OK) // Forget the successful reply.
	v = newVerifier()
	rotate(CommitRotation, 1, next, next, codes.OK)
	run(testKey, codes.Unauthenticated)
	run(next, codes.OK)
	rotate(PrepareRotation, 1, later, next, codes.FailedPrecondition)
	rotate(PrepareRotation, 2, later, next, codes.OK)
	rotate(CommitRotation, 1, next, next, codes.OK)
	rotate(CommitRotation, 2, later, later, codes.OK)
	run(next, codes.Unauthenticated)
	run(later, codes.OK)
	if _, err := NewRotatingCommandVerifier(8, testKey, path); err == nil {
		t.Fatal("loaded persisted state for another node")
	}
}

func TestRotationAuthenticationBindsMethodAndGeneration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires durable Unix sidecar storage")
	}
	now := time.Unix(1000, 0)
	v, err := newRotatingCommandVerifier(7, testKey, filepath.Join(t.TempDir(), "state"), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(commandTTL)
	payload, _ := EncodeRotationPayload(PrepareRotation, 1, rotationTestKey(1))
	ctx, err := withSignedRotation(context.Background(), PrepareRotation, payload, 7, testKey, now)
	if err != nil {
		t.Fatal(err)
	}
	md, _ := metadata.FromOutgoingContext(ctx)
	incoming := metadata.NewIncomingContext(context.Background(), md)
	changed, _ := EncodeRotationPayload(PrepareRotation, 2, rotationTestKey(1))
	if got := status.Code(v.Rotate(incoming, PrepareRotation, changed)); got != codes.Unauthenticated {
		t.Fatalf("modified payload got %v, want unauthenticated", got)
	}
	if hmac.Equal(rotationMAC(PrepareRotation, [keySize]byte{}, nil, payload), rotationMAC(CommitRotation, [keySize]byte{}, nil, payload)) {
		t.Fatal("rotation methods share the same HMAC domain")
	}
	if err := v.Rotate(incoming, PrepareRotation, payload); err != nil {
		t.Fatal(err)
	}
	if got := status.Code(v.Rotate(incoming, PrepareRotation, payload)); got != codes.Unauthenticated {
		t.Fatalf("duplicate signed request got %v, want unauthenticated", got)
	}
}

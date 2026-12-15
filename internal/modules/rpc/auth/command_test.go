package auth

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

var testKey = base64.RawURLEncoding.EncodeToString(make([]byte, 32))

func testVerifier(t *testing.T, capacity int) (*CommandVerifier, *time.Time) {
	t.Helper()
	now := time.Unix(1000, 0)
	v, err := newCommandVerifier(7, testKey, capacity, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	return v, &now
}

func testSignedRequest(t *testing.T, issued time.Time, node int64, key string, r *pb.TaskRequest) context.Context {
	t.Helper()
	value, err := signCommand(r, node, key, issued)
	if err != nil {
		t.Fatal(err)
	}
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs(commandHeader, value))
}

func TestCommandVerificationBindsRequestAndClock(t *testing.T) {
	r := &pb.TaskRequest{Id: 99, Command: "fixed test payload", Timeout: 10}
	otherKey := make([]byte, 32)
	otherKey[0] = 1
	for _, tc := range []struct {
		name   string
		issued time.Duration
		node   int64
		key    string
		mutate func(pb.TaskRequest) pb.TaskRequest
		code   codes.Code
	}{
		{"valid", 0, 7, testKey, nil, codes.OK},
		{"last valid second", -59 * time.Second, 7, testKey, nil, codes.OK},
		{"last valid nanosecond", -60*time.Second + time.Nanosecond, 7, testKey, nil, codes.OK},
		{"expires at 60 seconds", -60 * time.Second, 7, testKey, nil, codes.Unauthenticated},
		{"future issue time", time.Second, 7, testKey, nil, codes.Unauthenticated},
		{"wrong node", 0, 8, testKey, nil, codes.Unauthenticated},
		{"wrong key", 0, 7, base64.RawURLEncoding.EncodeToString(otherKey), nil, codes.Unauthenticated},
		{"different command", 0, 7, testKey, func(r pb.TaskRequest) pb.TaskRequest { r.Command += " "; return r }, codes.Unauthenticated},
		{"different timeout", 0, 7, testKey, func(r pb.TaskRequest) pb.TaskRequest { r.Timeout++; return r }, codes.Unauthenticated},
		{"different execution", 0, 7, testKey, func(r pb.TaskRequest) pb.TaskRequest { r.Id++; return r }, codes.Unauthenticated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, now := testVerifier(t, 2)
			ctx := testSignedRequest(t, now.Add(tc.issued), tc.node, tc.key, r)
			actual := *r
			if tc.mutate != nil {
				actual = tc.mutate(actual)
			}
			if got := status.Code(v.Verify(ctx, &actual)); got != tc.code {
				t.Fatalf("status = %v, want %v", got, tc.code)
			}
		})
	}
}

func TestSignedCommandMetadataRoundTrip(t *testing.T) {
	r := &pb.TaskRequest{Id: 99, Command: "fixed test payload", Timeout: 10}
	ctx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(commandHeader, "discard", "test-key", "retain"))
	ctx, err := WithSignedCommand(ctx, r, 7, testKey)
	if err != nil {
		t.Fatal(err)
	}
	md, _ := metadata.FromOutgoingContext(ctx)
	if len(md.Get(commandHeader)) != 1 || len(md.Get("test-key")) != 1 || md.Get("test-key")[0] != "retain" {
		t.Fatal("signing must replace only the algorithm's metadata field")
	}
	now := time.Now()
	v, err := newCommandVerifier(7, testKey, 1, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	v.readyAt = now // The clock-based startup behavior is tested separately.
	if err := v.Verify(metadata.NewIncomingContext(context.Background(), md), r); err != nil {
		t.Fatal(err)
	}
}

func TestVerifierRejectsEvenCorrectlySignedNonstandardLifetime(t *testing.T) {
	v, now := testVerifier(t, 1)
	r := &pb.TaskRequest{Id: 99, Command: "fixed test payload", Timeout: 10}
	for _, lifetime := range []time.Duration{commandTTL - time.Nanosecond, commandTTL + time.Nanosecond} {
		encoded, err := signCommand(r, 7, testKey, *now)
		if err != nil {
			t.Fatal(err)
		}
		credential, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		binary.BigEndian.PutUint64(credential[17:25], uint64(now.Add(lifetime).UnixNano()))
		copy(credential[headerSize:], commandMAC(v.key, credential[:headerSize], r))
		ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(commandHeader, base64.RawURLEncoding.EncodeToString(credential)))
		if got := status.Code(v.Verify(ctx, r)); got != codes.Unauthenticated {
			t.Fatalf("nonstandard lifetime %v returned %v", lifetime, got)
		}
	}
}

func TestCommandNonceConsumedOnceAndCacheFailsClosed(t *testing.T) {
	v, now := testVerifier(t, 1)
	r := &pb.TaskRequest{Id: 99, Command: "fixed test payload", Timeout: 10}
	ctx := testSignedRequest(t, *now, 7, testKey, r)
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v.Verify(ctx, r) == nil {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if got := accepted.Load(); got != 1 {
		t.Fatalf("accepted %d duplicate requests; want 1", got)
	}
	next := testSignedRequest(t, *now, 7, testKey, r)
	if got := status.Code(v.Verify(next, r)); got != codes.ResourceExhausted {
		t.Fatalf("full cache status = %v", got)
	}
	*now = now.Add(time.Minute)
	if err := v.Verify(testSignedRequest(t, *now, 7, testKey, r), r); err != nil {
		t.Fatalf("expired entry not pruned: %v", err)
	}
	*now = now.Add(-time.Second)
	if err := v.Verify(ctx, r); err == nil {
		t.Fatal("wall-clock rollback revived an expired request")
	}
}

func TestCommandRestartWaitAndMetadataValidation(t *testing.T) {
	v, now := testVerifier(t, 1)
	r := &pb.TaskRequest{Id: 99, Command: "fixed test payload", Timeout: 10}
	*now = now.Add(-time.Second)
	ctx := testSignedRequest(t, *now, 7, testKey, r)
	if got := status.Code(v.Verify(ctx, r)); got != codes.Unavailable {
		t.Fatalf("startup quarantine status = %v", got)
	}
	*now = now.Add(time.Second)
	md, _ := metadata.FromIncomingContext(ctx)
	md.Append(commandHeader, md.Get(commandHeader)[0])
	for _, malformed := range []context.Context{
		context.Background(),
		metadata.NewIncomingContext(context.Background(), md),
		metadata.NewIncomingContext(context.Background(), metadata.Pairs(commandHeader, "invalid")),
	} {
		if got := status.Code(v.Verify(malformed, r)); got != codes.Unauthenticated {
			t.Fatalf("malformed envelope status = %v", got)
		}
	}
}

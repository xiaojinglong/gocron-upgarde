package server

import (
	"context"
	"testing"

	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestUnconfiguredServerRejectsRun(t *testing.T) {
	resp, err := (Server{}).Run(context.Background(), &pb.TaskRequest{})
	if resp != nil || status.Code(err) != codes.Unauthenticated {
		t.Fatalf("unconfigured Run must reject before execution: response=%v error=%v", resp, err)
	}
}

func TestRotationWithoutVerifiedMutualTLSRejected(t *testing.T) {
	_, err := (Server{}).prepareNodeKey(context.Background(), wrapperspb.Bytes(make([]byte, 40)))
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("rotation without mTLS got %v", err)
	}
}

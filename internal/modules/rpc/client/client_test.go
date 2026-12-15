package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/rpc/grpcpool"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type rejectingTaskServer struct{ calls atomic.Int32 }

func (s *rejectingTaskServer) Run(context.Context, *pb.TaskRequest) (*pb.TaskResponse, error) {
	s.calls.Add(1)
	return nil, status.Error(codes.Unauthenticated, "rejected")
}

func TestStandaloneRejectsPooledPlaintextConnection(t *testing.T) {
	original := app.Setting
	app.Setting = &setting.Setting{}
	defer func() { app.Setting = original }()
	const host = "127.0.0.1"
	lis, err := net.Listen("tcp", host+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	port := lis.Addr().(*net.TCPAddr).Port
	srv := grpc.NewServer()
	fixture := &rejectingTaskServer{}
	pb.RegisterTaskServer(srv, fixture)
	defer srv.Stop()
	go srv.Serve(lis)
	defer grpcpool.Pool.ReleaseEndpoint(host, port)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := &pb.TaskRequest{Id: 1, Command: "fixed test payload"}
	key := strings.Repeat("A", 43)
	if _, err := ExecContextSigned(ctx, host, port, r, 7, key); !IsUncertainExecution(err) || fixture.calls.Load() != 1 {
		t.Fatalf("ordinary signed dispatch: calls=%d error=%v", fixture.calls.Load(), err)
	}
	app.Setting.EnableTLS = true // The existing pooled transport is still plaintext.
	keys := StandaloneKeys{CurrentKey: key, CurrentFingerprint: strings.Repeat("a", 64), PreviousKey: key, PreviousUntil: time.Now().Add(time.Hour)}
	if _, err := ExecContextStandalone(ctx, host, port, r, 7, keys); err == nil || fixture.calls.Load() != 1 {
		t.Fatalf("standalone must not dispatch over plaintext: calls=%d error=%v", fixture.calls.Load(), err)
	}
}

func TestDispatchUncertaintySurvivesErrorWrapping(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.Canceled, codes.Internal, codes.Unknown} {
		_, err := parseGRPCError(status.Error(code, "dispatch interrupted"))
		if !IsUncertainExecution(fmt.Errorf("attempt: %w", err)) {
			t.Errorf("%v error not marked uncertain", code)
		}
	}
	if IsUncertainExecution(errors.New("explicit task failure")) || IsUncertainExecution(nil) {
		t.Fatal("explicit task failure or success marked uncertain")
	}
}

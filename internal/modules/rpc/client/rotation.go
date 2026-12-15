package client

import (
	"context"
	"net"
	"strconv"
	"time"

	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// PrepareNodeKey stages nextKey with authentication from the node's current key.
func PrepareNodeKey(ctx context.Context, ip string, port int, nodeID, generation int64, currentKey, nextKey string) error {
	return rotateNodeKey(ctx, ip, port, nodeID, generation, auth.PrepareRotation, currentKey, nextKey)
}

// CommitNodeKey retires the old key; a fresh invocation is safe if a reply is lost.
func CommitNodeKey(ctx context.Context, ip string, port int, nodeID, generation int64, nextKey string) error {
	return rotateNodeKey(ctx, ip, port, nodeID, generation, auth.CommitRotation, nextKey, nextKey)
}

func rotateNodeKey(ctx context.Context, ip string, port int, nodeID, generation int64, action auth.RotationAction, signer, nextKey string) error {
	if app.Setting == nil || !app.Setting.EnableTLS {
		return status.Error(codes.FailedPrecondition, "node key rotation requires mutual TLS")
	}
	if ip == "" || port < 1 || port > 65535 {
		return status.Error(codes.InvalidArgument, "invalid node key rotation address")
	}
	payload, err := auth.EncodeRotationPayload(action, generation, nextKey)
	if err != nil {
		return err
	}
	defer clear(payload)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	certificate := auth.Certificate{
		CAFile:     app.Setting.CAFile,
		CertFile:   app.Setting.CertFile,
		KeyFile:    app.Setting.KeyFile,
		ServerName: ip,
	}
	creds, err := certificate.GetTransportCredsForClient()
	if err != nil {
		return status.Error(codes.FailedPrecondition, "node key rotation mutual TLS is not configured")
	}
	addr := net.JoinHostPort(ip, strconv.Itoa(port))
	// Do not reuse a possibly insecure Run pool connection; rotation is
	// infrequent and always uses fresh mutually authenticated TLS credentials.
	conn, err := grpc.NewClient("passthrough:///"+addr, grpc.WithTransportCredentials(creds), grpc.WithDisableRetry())
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, err = auth.WithSignedRotation(ctx, action, payload, nodeID, signer)
	if err != nil {
		return err
	}
	return conn.Invoke(ctx, string(action), wrapperspb.Bytes(payload), &emptypb.Empty{})
}

package server

import (
	"context"
	"crypto/tls"

	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

type keyRotationServer interface {
	prepareNodeKey(context.Context, *wrapperspb.BytesValue) (*emptypb.Empty, error)
	commitNodeKey(context.Context, *wrapperspb.BytesValue) (*emptypb.Empty, error)
}

func registerKeyRotation(server *grpc.Server, handler keyRotationServer) {
	server.RegisterService(&grpc.ServiceDesc{
		ServiceName: "gocron.NodeKeyRotation",
		HandlerType: (*keyRotationServer)(nil),
		Methods: []grpc.MethodDesc{
			{MethodName: "Prepare", Handler: keyRotationHandler(auth.PrepareRotation, keyRotationServer.prepareNodeKey)},
			{MethodName: "Commit", Handler: keyRotationHandler(auth.CommitRotation, keyRotationServer.commitNodeKey)},
		},
	}, handler)
}

func keyRotationHandler(action auth.RotationAction, call func(keyRotationServer, context.Context, *wrapperspb.BytesValue) (*emptypb.Empty, error)) grpc.MethodHandler {
	return func(srv any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
		req := new(wrapperspb.BytesValue)
		if err := decode(req); err != nil {
			return nil, err
		}
		handle := func(ctx context.Context, req any) (any, error) {
			return call(srv.(keyRotationServer), ctx, req.(*wrapperspb.BytesValue))
		}
		if interceptor == nil {
			return handle(ctx, req)
		}
		return interceptor(ctx, req, &grpc.UnaryServerInfo{Server: srv, FullMethod: string(action)}, handle)
	}
}

func (s Server) prepareNodeKey(ctx context.Context, req *wrapperspb.BytesValue) (*emptypb.Empty, error) {
	return s.rotateNodeKey(ctx, auth.PrepareRotation, req)
}

func (s Server) commitNodeKey(ctx context.Context, req *wrapperspb.BytesValue) (*emptypb.Empty, error) {
	return s.rotateNodeKey(ctx, auth.CommitRotation, req)
}

func (s Server) rotateNodeKey(ctx context.Context, action auth.RotationAction, req *wrapperspb.BytesValue) (*emptypb.Empty, error) {
	p, ok := peer.FromContext(ctx)
	if !ok || p == nil {
		return nil, errRotationTLS
	}
	tlsInfo, ok := p.AuthInfo.(credentials.TLSInfo)
	if !ok || !tlsInfo.State.HandshakeComplete || tlsInfo.State.Version < tls.VersionTLS12 || len(tlsInfo.State.VerifiedChains) == 0 {
		return nil, errRotationTLS
	}
	if err := s.verifier.Rotate(ctx, action, req.GetValue()); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

var errRotationTLS = status.Error(codes.Unauthenticated, "node key rotation requires verified mutual TLS")

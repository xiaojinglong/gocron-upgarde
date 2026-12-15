package server

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"github.com/ouqiang/gocron/internal/modules/utils"
	log "github.com/sirupsen/logrus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"
)

type Server struct{ verifier *auth.CommandVerifier }

var keepAlivePolicy = keepalive.EnforcementPolicy{
	MinTime:             10 * time.Second,
	PermitWithoutStream: true,
}

var keepAliveParams = keepalive.ServerParameters{
	MaxConnectionIdle: 30 * time.Second,
	Time:              30 * time.Second,
	Timeout:           3 * time.Second,
}

func (s Server) Run(ctx context.Context, req *pb.TaskRequest) (response *pb.TaskResponse, runErr error) {
	if err := s.verifier.Verify(ctx, req); err != nil {
		return nil, err
	}
	defer func() {
		if err := recover(); err != nil {
			log.Errorf("task handler panic: %T", err)
			response, runErr = nil, status.Error(codes.Internal, "execution aborted unexpectedly")
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.GetTimeout())*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	log.Infof("execute task start: [id: %d]", req.Id)
	output, err := utils.ExecShell(ctx, req.Command)
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	resp := new(pb.TaskResponse)
	resp.Output = output
	if err != nil {
		resp.Error = err.Error()
	} else {
		resp.Error = ""
	}
	log.Infof("execute task end: [id: %d failed: %t]", req.Id, err != nil)

	return resp, nil
}

func Start(addr string, enableTLS bool, certificate auth.Certificate, verifier *auth.CommandVerifier) {
	var tlsConfig *tls.Config
	if !enableTLS {
		host, _, err := net.SplitHostPort(addr)
		ip := net.ParseIP(host)
		if err != nil || ip == nil || !ip.IsLoopback() {
			log.Fatal("node RPC without TLS is restricted to literal loopback addresses")
		}
	} else {
		var err error
		tlsConfig, err = certificate.GetTLSConfigForServer()
		if err != nil {
			log.Fatal(err)
		}
	}
	grpcServer, err := newNodeServer(tlsConfig, verifier, enableTLS)
	if err != nil {
		log.Fatal(err)
	}
	serve(addr, grpcServer)
}

// StartStandalone starts a provisioned node. Only signed Task RPCs are
// registered; the hot rotation service is never exposed in this mode.
func StartStandalone(addr string, tlsConfig *tls.Config, verifier *auth.CommandVerifier) {
	grpcServer, err := newStandaloneServer(tlsConfig, verifier)
	if err != nil {
		log.Fatal(err)
	}
	serve(addr, grpcServer)
}

func newStandaloneServer(tlsConfig *tls.Config, verifier *auth.CommandVerifier) (*grpc.Server, error) {
	if tlsConfig == nil || tlsConfig.ClientAuth != tls.RequireAndVerifyClientCert || tlsConfig.ClientCAs == nil ||
		tlsConfig.MinVersion < tls.VersionTLS12 || len(tlsConfig.Certificates) == 0 || tlsConfig.GetConfigForClient != nil {
		return nil, errors.New("standalone node requires mutual TLS")
	}
	return newNodeServer(tlsConfig, verifier, false)
}

func newNodeServer(tlsConfig *tls.Config, verifier *auth.CommandVerifier, rotation bool) (*grpc.Server, error) {
	if verifier == nil {
		return nil, errors.New("node command authentication is required")
	}
	opts := []grpc.ServerOption{
		grpc.KeepaliveParams(keepAliveParams),
		grpc.KeepaliveEnforcementPolicy(keepAlivePolicy),
	}
	if tlsConfig != nil {
		opt := grpc.Creds(credentials.NewTLS(tlsConfig))
		opts = append(opts, opt)
	}
	server := grpc.NewServer(opts...)
	pb.RegisterTaskServer(server, Server{verifier: verifier})
	if tlsConfig != nil && rotation {
		registerKeyRotation(server, Server{verifier: verifier})
	}
	return server, nil
}

func serve(addr string, server *grpc.Server) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Infof("server listen on %s", addr)
	log.Info("signed command authentication may return unavailable for 60 seconds at startup (restart replay protection)")

	go func() {
		if err := server.Serve(l); err != nil {
			log.Fatal(err)
		}
	}()

	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	for {
		s := <-c
		log.Infoln("收到信号 -- ", s)
		switch s {
		case syscall.SIGHUP:
			log.Infoln("收到终端断开信号, 忽略")
		case syscall.SIGINT, syscall.SIGTERM:
			log.Info("应用准备退出")
			server.GracefulStop()
			return
		}
	}

}

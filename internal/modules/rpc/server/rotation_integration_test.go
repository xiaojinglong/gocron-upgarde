package server

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
	"github.com/ouqiang/gocron/internal/modules/rpc/client"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

// Run with GOCRON_TEST_ROTATION_MTLS=1; this test honors the production
// authentication warmup rather than replacing the node clock or wait period.
func TestRotationMutualTLSLostReplies(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getenv("GOCRON_TEST_ROTATION_MTLS") != "1" {
		t.Skip("enable GOCRON_TEST_ROTATION_MTLS on Unix for the minute-long loopback test")
	}
	dir := t.TempDir()
	initial := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{42}, 32))
	next := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{43}, 32))
	verifier, err := auth.NewRotatingCommandVerifier(7, initial, filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	caFile, serverCert, clientCert := rotationTestTLSFiles(t, dir)
	previous := app.Setting
	app.Setting = &setting.Setting{EnableTLS: true, CAFile: caFile, CertFile: clientCert, KeyFile: filepath.Join(dir, "client.key")}
	t.Cleanup(func() { app.Setting = previous })
	config, err := (auth.Certificate{CAFile: caFile, CertFile: serverCert, KeyFile: filepath.Join(dir, "server.key")}).GetTLSConfigForServer()
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	port := lis.Addr().(*net.TCPAddr).Port
	lost := map[string]bool{}
	// Calls are sequential. A buffered channel serializes access to the
	// interceptor state if the client tears down a connection during a reply.
	lock := make(chan struct{}, 1)
	intercept := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		resp, err := handler(ctx, req)
		if err != nil {
			return resp, err
		}
		lock <- struct{}{}
		defer func() { <-lock }()
		if !lost[info.FullMethod] {
			lost[info.FullMethod] = true
			return nil, status.Error(codes.Unavailable, "test: reply lost after server persisted transition")
		}
		return resp, nil
	}
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(config)), grpc.UnaryInterceptor(intercept))
	registerKeyRotation(srv, Server{verifier: verifier})
	t.Cleanup(srv.Stop)
	go func() { _ = srv.Serve(lis) }()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	prepare := func() error { return client.PrepareNodeKey(ctx, "127.0.0.1", port, 7, 1, initial, next) }
	commit := func() error { return client.CommitNodeKey(ctx, "127.0.0.1", port, 7, 1, next) }
	for {
		if err := prepare(); status.Code(err) == codes.Unavailable && status.Convert(err).Message() == "node command authentication warming up" {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(time.Second):
			}
			continue
		} else if status.Code(err) != codes.Unavailable || status.Convert(err).Message() != "test: reply lost after server persisted transition" {
			t.Fatalf("expected lost Prepare reply, got %v", err)
		}
		break
	}
	if err := prepare(); err != nil {
		t.Fatalf("Prepare retry: %v", err)
	}
	if err := commit(); status.Code(err) != codes.Unavailable || status.Convert(err).Message() != "test: reply lost after server persisted transition" {
		t.Fatalf("expected lost Commit reply, got %v", err)
	}
	if err := commit(); err != nil {
		t.Fatalf("Commit retry: %v", err)
	}
}

func rotationTestTLSFiles(t *testing.T, dir string) (caFile, serverCert, clientCert string) {
	t.Helper()
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	write := func(name string, cert *x509.Certificate, parentKey *ecdsa.PrivateKey) (string, *ecdsa.PrivateKey) {
		t.Helper()
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if parentKey == nil {
			parentKey = key
		}
		certDER, err := x509.CreateCertificate(rand.Reader, cert, ca, &key.PublicKey, parentKey)
		if err != nil {
			t.Fatal(err)
		}
		certFile := filepath.Join(dir, name+".crt")
		if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}), 0o600); err != nil {
			t.Fatal(err)
		}
		if name != "ca" {
			keyDER, err := x509.MarshalECPrivateKey(key)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name+".key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return certFile, key
	}
	caFile, caKey := write("ca", ca, nil)
	serverCert, _ = write("server", &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, caKey)
	clientCert, _ = write("client", &x509.Certificate{SerialNumber: big.NewInt(3), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}, caKey)
	return caFile, serverCert, clientCert
}

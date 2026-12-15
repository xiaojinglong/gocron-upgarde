package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// The fixture accepts only verified command requests and returns a fixed value;
// it never interprets the command as shell code.
type signedTLSFixture struct {
	verifier *CommandVerifier
	calls    atomic.Int32
}

func (s *signedTLSFixture) Run(ctx context.Context, req *pb.TaskRequest) (*pb.TaskResponse, error) {
	s.calls.Add(1)
	if err := s.verifier.Verify(ctx, req); err != nil {
		return nil, err
	}
	return &pb.TaskResponse{Output: "verified"}, nil
}

func TestSignedCommandOverMutualTLS(t *testing.T) {
	client, _, _ := signedTLSClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := &pb.TaskRequest{Id: 99, Command: "fixed test payload", Timeout: 10}
	ctx, err := WithSignedCommand(ctx, r, 7, testKey)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Run(ctx, r)
	if err != nil || resp.GetOutput() != "verified" {
		t.Fatalf("signed mutual TLS RPC failed: %v", err)
	}
}

func TestStandaloneCommandOverMutualTLS(t *testing.T) {
	client, server, fingerprint := signedTLSClient(t)
	other := strings.Repeat("a", 64)
	otherKey := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("b", 32)))
	until := time.Now().Add(time.Hour)
	current := StandaloneKeys{CurrentKey: testKey, CurrentFingerprint: fingerprint, PreviousKey: otherKey, PreviousFingerprint: other, PreviousUntil: until}
	previous := StandaloneKeys{CurrentKey: otherKey, CurrentFingerprint: other, PreviousKey: testKey, PreviousFingerprint: fingerprint, PreviousUntil: until}
	legacy, expired, revoked, unknown, wrong, malformed := previous, previous, previous, previous, current, previous
	legacy.PreviousFingerprint = ""
	expired.PreviousUntil = time.Now()
	revoked.PreviousAllowed = func() bool { return false }
	unknown.PreviousFingerprint = strings.Repeat("c", 64)
	wrong.CurrentKey, wrong.PreviousKey, wrong.PreviousFingerprint = otherKey, testKey, ""
	malformed.CurrentFingerprint = ""
	for _, tc := range []struct {
		name    string
		keys    StandaloneKeys
		calls   int32
		success bool
	}{
		{"current", current, 1, true}, {"previous", previous, 1, true},
		{"legacy", legacy, 1, true}, {"expired", expired, 0, false},
		{"revoked", revoked, 0, false}, {"unknown", unknown, 0, false},
		{"invalid current pin", malformed, 0, false}, {"bad signature no fallback", wrong, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := server.calls.Load()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r := &pb.TaskRequest{Id: 99, Command: "fixed test payload", Timeout: 10}
			ctx, err := WithSignedCommand(ctx, r, 7, otherKey) // Must be replaced, not appended.
			if err != nil {
				t.Fatal(err)
			}
			ctx, creds := WithStandaloneCommand(ctx, r, 7, tc.keys)
			resp, err := client.Run(ctx, r, grpc.PerRPCCredentials(creds))
			if (err == nil) != tc.success || tc.success && resp.GetOutput() != "verified" {
				t.Fatalf("unexpected RPC result: %v", err)
			}
			if got := server.calls.Load() - before; got != tc.calls {
				t.Fatalf("got %d Run calls, want %d", got, tc.calls)
			}
		})
	}
}

func signedTLSClient(t *testing.T) (pb.TaskClient, *signedTLSFixture, string) {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
	}
	caFile, caKey := writeTestCertificate(t, dir, "ca", ca, ca, nil)
	serverFile, _ := writeTestCertificate(t, dir, "server", &x509.Certificate{
		SerialNumber: big.NewInt(2), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		DNSNames: []string{"localhost"}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, ca, caKey)
	clientFile, _ := writeTestCertificate(t, dir, "client", &x509.Certificate{
		SerialNumber: big.NewInt(3), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}, ca, caKey)

	serverTLS, err := (Certificate{CAFile: caFile, CertFile: serverFile, KeyFile: filepath.Join(dir, "server.key")}).GetTLSConfigForServer()
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewCommandVerifier(7, testKey)
	if err != nil {
		t.Fatal(err)
	}
	v.readyAt = time.Now() // The full startup quarantine has its own clock-based test.
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lis.Close() })
	srv := grpc.NewServer(grpc.Creds(credentials.NewTLS(serverTLS)))
	server := &signedTLSFixture{verifier: v}
	pb.RegisterTaskServer(srv, server)
	t.Cleanup(srv.Stop)
	go srv.Serve(lis)

	clientTLS, err := (Certificate{CAFile: caFile, CertFile: clientFile, KeyFile: filepath.Join(dir, "client.key"), ServerName: "localhost"}).GetTransportCredsForClient()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient("passthrough:///"+lis.Addr().String(), grpc.WithTransportCredentials(clientTLS))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	digest := sha256.Sum256(serverTLS.Certificates[0].Certificate[0])
	return pb.NewTaskClient(conn), server, hex.EncodeToString(digest[:])
}

func writeTestCertificate(t *testing.T, dir, name string, cert, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (string, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if parentKey == nil {
		parentKey = key
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, name+".crt")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	if name != "ca" {
		keyDER, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".key"), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return certPath, key
}

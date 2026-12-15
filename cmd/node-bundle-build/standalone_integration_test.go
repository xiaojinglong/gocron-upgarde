package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"debug/elf"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
)

// Run with GOCRON_TEST_OFFLINE_BUILDER=1 in the configured builder image
// without external networking, with an executable tmpfs-backed /tmp for this
// test, and with /bin/bash for the task execution assertion.
func TestStandaloneArtifact(t *testing.T) {
	if os.Getenv("GOCRON_TEST_OFFLINE_BUILDER") != "1" {
		t.Skip("requires offline Go builder layout and tmpfs")
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Fatal("expected Linux amd64 or arm64")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	addr := listener.Addr().String()
	listener.Close()
	expires := time.Now().Add(time.Hour)
	cert := func(serial int64, isCA bool, eku x509.ExtKeyUsage) *x509.Certificate {
		c := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: expires.Add(-2 * time.Hour), NotAfter: expires, IsCA: isCA, BasicConstraintsValid: true}
		if isCA {
			c.KeyUsage = x509.KeyUsageCertSign
		} else {
			c.KeyUsage = x509.KeyUsageDigitalSignature
			c.ExtKeyUsage = []x509.ExtKeyUsage{eku}
		}
		return c
	}
	serverCA := cert(1, true, 0)
	serverCAPEM, serverCAKey := makeCertificate(t, serverCA, serverCA, nil)
	clientCA := cert(2, true, 0)
	clientCAPEM, clientCAKey := makeCertificate(t, clientCA, clientCA, nil)
	serverLeaf := cert(3, false, x509.ExtKeyUsageServerAuth)
	serverLeaf.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	serverPEM, serverKey := makeCertificate(t, serverLeaf, serverCA, serverCAKey)
	clientPEM, clientKey := makeCertificate(t, cert(4, false, x509.ExtKeyUsageClientAuth), clientCA, clientCAKey)
	roguePEM, rogueKey := makeCertificate(t, cert(5, false, x509.ExtKeyUsageClientAuth), serverCA, serverCAKey)
	clientPair := keypair(t, clientPEM, clientKey)
	roguePair := keypair(t, roguePEM, rogueKey)
	serverRoots := x509.NewCertPool()
	if !serverRoots.AppendCertsFromPEM(serverCAPEM) {
		t.Fatal("cannot add server trust root")
	}
	key := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{42}, 32))
	wire, err := json.Marshal(auth.StandaloneNode{ID: 72, Port: port, Key: key, CertPEM: string(serverPEM), KeyPEM: string(keypairPEM(t, serverKey)), ClientCAPEM: string(clientCAPEM)})
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"amd64", "arm64"} {
		var out bytes.Buffer
		if err := build("linux-"+arch, bytes.NewReader(wire), &out); err != nil {
			t.Fatal(err)
		}
		artifact, err := elf.NewFile(bytes.NewReader(out.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if machine := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[arch]; artifact.Machine != machine {
			t.Fatalf("wrong architecture in %s download", arch)
		}
		for _, segment := range artifact.Progs {
			if segment.Type == elf.PT_INTERP {
				t.Fatal("standalone binary requires an external loader")
			}
		}
		if arch != runtime.GOARCH {
			continue
		}
		work := t.TempDir()
		binary := filepath.Join(work, "gocron-node")
		if err := os.WriteFile(binary, out.Bytes(), 0700); err != nil {
			t.Fatal(err)
		}
		if err := exec.Command(binary, "-allow-root", "-allow-insecure").Run(); err == nil {
			t.Fatal("standalone accepted insecure override")
		}
		proc := exec.Command(binary, "-allow-root")
		proc.Dir = work
		proc.Env = []string{"GOCRON_NODE_ID=18", "GOCRON_NODE_KEY_FILE=/not-present", "GOCRON_NODE_ROTATION_STATE_FILE=/not-present"}
		if err := proc.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = proc.Process.Kill(); _ = proc.Wait() }()
		checkStandaloneRPCs(t, addr, serverRoots, clientPair, roguePair, key)
		entries, err := os.ReadDir(work)
		if err != nil || len(entries) != 1 {
			t.Fatal("standalone wrote runtime config or state files")
		}
	}
	var legacy bytes.Buffer
	if err := build("linux-"+runtime.GOARCH, bytes.NewBufferString(key+"\n"), &legacy); err != nil {
		t.Fatal("legacy bootstrap no longer builds:", err)
	}
	if _, err := elf.NewFile(bytes.NewReader(legacy.Bytes())); err != nil {
		t.Fatal("legacy bootstrap no longer produces an ELF binary:", err)
	}
}

func checkStandaloneRPCs(t *testing.T, addr string, serverRoots *x509.CertPool, client, rogue tls.Certificate, key string) {
	t.Helper()
	newClient := func(pairs ...tls.Certificate) *grpc.ClientConn {
		conn, err := grpc.NewClient("passthrough:///"+addr, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: serverRoots, Certificates: pairs})))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	conn := newClient(client)
	request := &pb.TaskRequest{Id: 19, Command: "printf standalone-ok", Timeout: 10}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := pb.NewTaskClient(conn).Run(ctx, request, grpc.WaitForReady(true)); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("trusted unsigned command not rejected: %v", err)
	}
	for _, client := range []*grpc.ClientConn{newClient(), newClient(rogue)} {
		if _, err := pb.NewTaskClient(client).Run(ctx, request); status.Code(err) != codes.Unavailable {
			t.Fatalf("missing or untrusted TLS identity reached the RPC: %v", err)
		}
	}
	if err := conn.Invoke(ctx, "/gocron.NodeKeyRotation/Prepare", &emptypb.Empty{}, &emptypb.Empty{}); status.Code(err) != codes.Unimplemented {
		t.Fatalf("rotation exposed by standalone node: %v", err)
	}
	wrongNode, err := auth.WithSignedCommand(ctx, request, 18, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pb.NewTaskClient(conn).Run(wrongNode, request); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("wrong signed identity not rejected: %v", err)
	}
	deadline, cancelDeadline := context.WithTimeout(context.Background(), 66*time.Second)
	defer cancelDeadline()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		signed, err := auth.WithSignedCommand(deadline, request, 72, key)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := pb.NewTaskClient(conn).Run(signed, request)
		if err == nil {
			if resp.GetOutput() != "standalone-ok" || resp.GetError() != "" {
				t.Fatal("valid signed command did not return expected output")
			}
			if _, err := pb.NewTaskClient(conn).Run(signed, request); status.Code(err) != codes.Unauthenticated {
				t.Fatalf("replayed signature not rejected: %v", err)
			}
			return
		}
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("valid signed command not accepted: %v", err)
		}
		select {
		case <-ticker.C:
		case <-deadline.Done():
			t.Fatal("standalone verifier did not become ready")
		}
	}
}

func makeCertificate(t *testing.T, cert, parent *x509.Certificate, signer *ecdsa.PrivateKey) ([]byte, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if signer == nil {
		signer = key
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, parent, key.Public(), signer)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key
}

func keypairPEM(t *testing.T, key *ecdsa.PrivateKey) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func keypair(t *testing.T, cert []byte, key *ecdsa.PrivateKey) tls.Certificate {
	t.Helper()
	pair, err := tls.X509KeyPair(cert, keypairPEM(t, key))
	if err != nil {
		t.Fatal(err)
	}
	return pair
}

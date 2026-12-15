package host

import (
	"archive/zip"
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"gopkg.in/macaron.v1"
)

func TestCreateBundleRejectsInvalidRequestsBeforeBuilding(t *testing.T) {
	for _, tc := range []struct {
		name, address, platform string
		admin                   bool
		status                  int
	}{
		{"non-admin", "node.example", "linux-amd64", false, http.StatusForbidden},
		{"platform traversal", "node.example", "../../bin/sh", true, http.StatusBadRequest},
		{"shell metacharacters", "node.example;echo", "linux-amd64", true, http.StatusBadRequest},
		{"wildcard DNS", "*.example", "linux-arm64", true, http.StatusBadRequest},
		{"unavailable configuration", "node.example", "linux-arm64", true, http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := macaron.New()
			s.Use(func(ctx *macaron.Context) {
				ctx.Data["uid"] = 1
				if tc.admin {
					ctx.Data["is_admin"] = 1
				}
			})
			s.Post("/create-bundle", CreateBundle)
			form := url.Values{"name": {tc.address}, "alias": {"node"}, "port": {"5921"}, "platform": {tc.platform}}
			req := httptest.NewRequest(http.MethodPost, "/create-bundle", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			s.ServeHTTP(rec, req)
			if rec.Code != tc.status || rec.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("got HTTP %d %v: %s", rec.Code, rec.Header(), rec.Body)
			}
		})
	}
}

func TestNodeBundleArchiveUsesEmbeddedKeyAndPrivateTLSFiles(t *testing.T) {
	data, err := makeBundleZIP(42, 5921, "127.0.0.1", []byte("executable"), bundleTLS{certPEM: []byte("cert"), keyPEM: []byte("private"), clientCAPEM: []byte("scheduler CA")})
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"node-id": "42\n", "gocron-node": "executable", "node.crt": "cert", "node.key": "private", "scheduler-ca.pem": "scheduler CA", "start.sh": "", "README.txt": ""}
	if len(z.File) != len(want) {
		t.Fatalf("got %d files; want %d", len(z.File), len(want))
	}
	for _, f := range z.File {
		content, ok := want[f.Name]
		if !ok {
			t.Fatalf("unexpected bundle entry %q", f.Name)
		}
		delete(want, f.Name)
		reader, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(reader)
		reader.Close()
		if err != nil || content != "" && string(b) != content {
			t.Fatalf("incorrect contents for %q", f.Name)
		}
		if f.Mode().Perm()&0o077 != 0 {
			t.Fatalf("entry %q is not owner-only: %v", f.Name, f.Mode())
		}
		if f.Name == "start.sh" && (f.Mode().Perm()&0o100 == 0 || !strings.Contains(string(b), `GOCRON_NODE_ROTATION_STATE_FILE`) || strings.Contains(string(b), "export GOCRON_NODE_KEY_FILE=") || !strings.Contains(string(b), `-s '0.0.0.0:5921'`)) {
			t.Fatalf("incorrect launcher: %s", b)
		}
	}
}

func TestNodeBundleExecutableWriterEnforcesLimitForPipedOutput(t *testing.T) {
	output := &bundleExecutableBuffer{}
	if _, ok := any(output).(io.ReaderFrom); ok {
		t.Fatal("io.Copy can bypass the bounded writer through ReaderFrom")
	}
	if n, err := output.Write(make([]byte, bundleMaxExecutable+1)); n != 0 || err == nil {
		t.Fatal("oversized compiler output accepted")
	}
}

func TestNodeBundleBuilderReceivesInitialKeyThroughStdinOnly(t *testing.T) {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("Linux executable fixture")
	}
	// The Go test executable is a local ELF fixture. Use a wrapper that
	// rejects extra args and appends exactly what the builder sees on stdin.
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOCRON_BUNDLE_TEST_ELF", program)
	platform := "linux-" + runtime.GOARCH
	t.Setenv("GOCRON_BUNDLE_TEST_PLATFORM", platform)
	builder := filepath.Join(t.TempDir(), "builder")
	if err := os.WriteFile(builder, []byte(`#!/bin/sh
set -eu
[ "$#" -eq 1 ] && [ "$1" = "$GOCRON_BUNDLE_TEST_PLATFORM" ] || exit 1
cat "$GOCRON_BUNDLE_TEST_ELF" -
`), 0o700); err != nil {
		t.Fatal(err)
	}
	executable, err := buildBundleExecutable(t.Context(), builder, platform, [32]byte{})
	if err != nil || !bytes.HasSuffix(executable, []byte(strings.Repeat("A", 43)+"\n")) {
		t.Fatalf("builder did not receive the expected key on stdin: %v", err)
	}
}

func TestNodeBundleIssuesUniqueServerOnlyCerts(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caKey.Public(), caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	var previous []byte
	var previousSerial *big.Int
	for _, target := range []string{"node.example.net", "192.0.2.2", "2001:db8::3"} {
		issued, err := issueBundleCertificate(now, target, ca, caKey)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tls.X509KeyPair(issued.certPEM, issued.keyPEM); err != nil {
			t.Fatal(err)
		}
		block, _ := pem.Decode(issued.certPEM)
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			t.Fatal(err)
		}
		if cert.IsCA || len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth || cert.NotAfter.After(ca.NotAfter) {
			t.Fatalf("not a bounded server-only leaf")
		}
		if net.ParseIP(target) != nil && len(cert.IPAddresses) != 1 || net.ParseIP(target) == nil && len(cert.DNSNames) != 1 {
			t.Fatalf("unexpected SAN for %s", target)
		}
		if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, DNSName: target, CurrentTime: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, CurrentTime: now}); err == nil {
			t.Fatal("certificate incorrectly permits client authentication")
		}
		if bytes.Equal(previous, issued.keyPEM) || previousSerial != nil && cert.SerialNumber.Cmp(previousSerial) == 0 {
			t.Fatal("reused key or serial")
		}
		previous, previousSerial = issued.keyPEM, cert.SerialNumber
	}
}

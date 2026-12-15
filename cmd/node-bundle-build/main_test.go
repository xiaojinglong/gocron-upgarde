package main

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
)

func TestBuildMemoryDirectory(t *testing.T) {
	if !onTmpfs("/dev/shm") || onTmpfs(os.TempDir()) {
		t.Skip("requires standard Linux Docker mounts")
	}
	if got := buildTempDir(); got != "/dev/shm" {
		t.Fatalf("expected Docker shared memory, got %q", got)
	}
	work, err := os.MkdirTemp("/dev/shm", "gocron-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(work)
	t.Setenv("TMPDIR", work)
	if got := buildTempDir(); got != work {
		t.Fatal("must preserve an explicitly mounted tmpfs")
	}
}

func TestBuilderRejectsInvalidInputBeforeCompiling(t *testing.T) {
	for _, fixture := range []struct{ platform, key, want string }{
		{"linux-386", "", "unsupported node platform"},
		{"linux-arm64", "short\n", "invalid bootstrap key input"},
		{"linux-amd64", strings.Repeat("?", 43) + "\n", "invalid bootstrap key encoding"},
		{"linux-amd64", strings.Repeat("A", 43) + "\nextra", "invalid bootstrap key input"},
	} {
		var out bytes.Buffer
		err := build(fixture.platform, strings.NewReader(fixture.key), &out)
		if err == nil || err.Error() != fixture.want || out.Len() != 0 {
			t.Fatalf("platform %q: unexpected result %v (%d bytes)", fixture.platform, err, out.Len())
		}
	}
}

func TestStandaloneTLSRequiresExactPublicAndPrivateMaterial(t *testing.T) {
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	roots, issuer := makeCertificate(t, root, root, nil)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: root.NotBefore, NotAfter: root.NotAfter, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"localhost"}}
	cert, signer := makeCertificate(t, leaf, root, issuer)
	key := keypairPEM(t, signer)
	valid := auth.StandaloneNode{ID: 4, Port: 5921, Key: base64.RawURLEncoding.EncodeToString(make([]byte, 32)), CertPEM: string(cert), KeyPEM: string(key), ClientCAPEM: string(roots)}
	if _, _, _, err := valid.ServerConfig(); err != nil {
		t.Fatal("valid TLS configuration was rejected")
	}
	for _, mutate := range []func(*auth.StandaloneNode){
		func(c *auth.StandaloneNode) { c.CertPEM += string(key) },
		func(c *auth.StandaloneNode) { c.KeyPEM += string(keypairPEM(t, issuer)) },
		func(c *auth.StandaloneNode) { c.ClientCAPEM += string(keypairPEM(t, issuer)) },
		func(c *auth.StandaloneNode) { c.ClientCAPEM = string(cert) },
		func(c *auth.StandaloneNode) { c.KeyPEM = string(keypairPEM(t, issuer)) },
		func(c *auth.StandaloneNode) {
			client := *leaf
			client.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
			pem, signer := makeCertificate(t, &client, root, issuer)
			c.CertPEM, c.KeyPEM = string(pem), string(keypairPEM(t, signer))
		},
	} {
		config := valid
		mutate(&config)
		if _, _, _, err := config.ServerConfig(); err == nil {
			t.Fatal("invalid or mixed-usage TLS material was accepted")
		}
	}
}

func TestStandaloneInputRejectsMalformedJSONBeforeCompilation(t *testing.T) {
	for _, input := range []string{
		`{"id":0,"port":5921,"key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","cert_pem":"a","key_pem":"b","client_ca_pem":"c"}`,
		`{"id":1,"id":1,"port":5921,"key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","cert_pem":"a","key_pem":"b","client_ca_pem":"c"}`,
		`{"ID":1,"port":5921}`, `{"id":1} null`, `{"unexpected":"unsafe"}`,
		"{" + strings.Repeat(" ", 1<<20) + "}",
	} {
		var out bytes.Buffer
		if err := build("linux-amd64", strings.NewReader(input), &out); err == nil || err.Error() != "invalid standalone node configuration" || out.Len() != 0 {
			t.Fatalf("invalid standalone request leaked or was accepted: %v (%d bytes)", err, out.Len())
		}
	}
}

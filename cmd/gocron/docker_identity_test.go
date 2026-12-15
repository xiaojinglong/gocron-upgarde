package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var identityEnv = map[string]string{
	"GOCRON_RPC_TLS_DIR":           "client",
	"GOCRON_NODE_BUNDLE_CA_CERT":   "bundle/ca.pem",
	"GOCRON_NODE_BUNDLE_CA_KEY":    "bundle/ca.key",
	"GOCRON_NODE_BUNDLE_CLIENT_CA": "bundle/client-ca.pem",
}

func resetIdentityEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GOCRON_DOCKER_AUTO_TLS", "1")
	t.Setenv("GOCRON_NODE_BUNDLE_BUILDER", "")
	for k := range identityEnv {
		t.Setenv(k, "")
	}
}

func TestDockerIdentityExternal(t *testing.T) {
	for _, mode := range []string{"native", "compose", "partial"} {
		t.Run(mode, func(t *testing.T) {
			resetIdentityEnv(t)
			conf := t.TempDir()
			want := map[string]string{"GOCRON_NODE_BUNDLE_BUILDER": "/custom/builder"}
			if mode == "native" {
				t.Setenv("GOCRON_DOCKER_AUTO_TLS", "")
			}
			if mode == "compose" {
				for k, v := range identityEnv {
					want[k] = "/external/" + v
				}
			}
			if mode == "partial" {
				want["GOCRON_RPC_TLS_DIR"] = "/external/client"
			}
			for k, v := range want {
				t.Setenv(k, v)
			}
			err := configureDockerIdentity(conf)
			if (err != nil) != (mode == "partial") {
				t.Fatalf("unexpected result: %v", err)
			}
			for k, v := range want {
				if os.Getenv(k) != v {
					t.Fatalf("overrode %s", k)
				}
			}
			files, err := os.ReadDir(conf)
			if err != nil || len(files) != 0 {
				t.Fatalf("unexpected generation: %v", err)
			}
		})
	}
}

func identityRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDockerIdentityFreshAndRestart(t *testing.T) {
	resetIdentityEnv(t)
	conf := t.TempDir()
	base := filepath.Join(conf, "identity")
	if err := configureDockerIdentity(conf); err != nil {
		t.Fatal(err)
	}
	for k, v := range identityEnv {
		if os.Getenv(k) != filepath.Join(base, v) {
			t.Fatalf("incorrect %s", k)
		}
	}
	if os.Getenv("GOCRON_NODE_BUNDLE_BUILDER") != "/app/node-bundle-build" {
		t.Fatal("missing builder")
	}
	before := map[string][]byte{}
	if err := filepath.Walk(base, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		perm := os.FileMode(0600)
		if info.IsDir() {
			perm = 0700
		} else {
			before[path] = identityRead(t, path)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != perm {
			t.Fatalf("unsafe permissions: %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(before) != 6 {
		t.Fatalf("unexpected file count: %d", len(before))
	}
	read := func(name string) []byte { return before[filepath.Join(base, name)] }
	client, err := tls.X509KeyPair(read("client/cert.pem"), read("client/key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := tls.X509KeyPair(read("bundle/ca.pem"), read("bundle/ca.key"))
	if err != nil {
		t.Fatal(err)
	}
	clientRoots := x509.NewCertPool()
	serverRoots := x509.NewCertPool()
	if !clientRoots.AppendCertsFromPEM(read("bundle/client-ca.pem")) || !serverRoots.AppendCertsFromPEM(read("client/ca.pem")) {
		t.Fatal("invalid trust roots")
	}
	opts := x509.VerifyOptions{Roots: clientRoots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if _, err := client.Leaf.Verify(opts); err != nil {
		t.Fatal(err)
	}
	opts.Roots = serverRoots
	if _, err := client.Leaf.Verify(opts); err == nil {
		t.Fatal("server root trusted scheduler client")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{DNSNames: []string{"node.example"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, issuer.Leaf, key.Public(), issuer.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	node, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := node.Verify(x509.VerifyOptions{Roots: serverRoots, DNSName: "node.example"}); err != nil {
		t.Fatal(err)
	}
	resetIdentityEnv(t)
	if err := os.WriteFile(filepath.Join(conf, "app.ini"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := configureDockerIdentity(conf); err != nil {
		t.Fatal(err)
	}
	for path, data := range before {
		if !bytes.Equal(data, identityRead(t, path)) {
			t.Fatalf("changed %s", path)
		}
	}
}

func TestDockerIdentityMissing(t *testing.T) {
	for _, marker := range []string{"app.ini", "install.lock", ".version", "identity", ".identity-stale"} {
		t.Run(marker, func(t *testing.T) {
			resetIdentityEnv(t)
			conf := t.TempDir()
			if err := os.Mkdir(filepath.Join(conf, marker), 0700); err != nil {
				t.Fatal(err)
			}
			if err := configureDockerIdentity(conf); err == nil {
				t.Fatal("accepted incomplete state")
			}
			files, err := os.ReadDir(conf)
			if err != nil || len(files) != 1 || files[0].Name() != marker {
				t.Fatal("modified existing state")
			}
		})
	}
}

func TestDockerIdentityDamaged(t *testing.T) {
	for _, damage := range []string{"missing", "key mismatch", "wrong trust", "corrupt", "readonly", "exposed", "symlink", "pem headers", "wrong key label"} {
		t.Run(damage, func(t *testing.T) {
			if runtime.GOOS == "windows" && (damage == "readonly" || damage == "exposed" || damage == "symlink") {
				t.Skip("Unix permissions")
			}
			resetIdentityEnv(t)
			conf := t.TempDir()
			if err := configureDockerIdentity(conf); err != nil {
				t.Fatal(err)
			}
			resetIdentityEnv(t)
			dir := filepath.Join(conf, "identity")
			path := filepath.Join(dir, "client/key.pem")
			caKey := filepath.Join(dir, "bundle/ca.key")
			orig := identityRead(t, caKey)
			var err error
			switch damage {
			case "missing":
				err = os.Remove(path)
			case "key mismatch":
				err = os.WriteFile(path, orig, 0600)
			case "wrong trust":
				err = os.WriteFile(filepath.Join(dir, "client/ca.pem"), identityRead(t, filepath.Join(dir, "bundle/client-ca.pem")), 0600)
			case "corrupt":
				err = os.WriteFile(path, []byte("sensitive-value"), 0600)
			case "pem headers":
				cert := filepath.Join(dir, "client/cert.pem")
				block, _ := pem.Decode(identityRead(t, cert))
				block.Headers = map[string]string{"Comment": "unexpected header"}
				err = os.WriteFile(cert, pem.EncodeToMemory(block), 0600)
			case "wrong key label":
				block, _ := pem.Decode(identityRead(t, path))
				block.Type = "RSA PRIVATE KEY"
				err = os.WriteFile(path, pem.EncodeToMemory(block), 0600)
			case "readonly":
				err = os.Chmod(path, 0400)
			case "exposed":
				err = os.Chmod(path, 0644)
			case "symlink":
				if err = os.Rename(path, path+".old"); err == nil {
					err = os.Symlink(path+".old", path)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			err = configureDockerIdentity(conf)
			if err == nil || strings.Contains(err.Error(), "sensitive-value") || strings.Contains(err.Error(), "PRIVATE KEY") {
				t.Fatal("expected safe failure")
			}
			if os.Getenv("GOCRON_RPC_TLS_DIR") != "" || !bytes.Equal(orig, identityRead(t, caKey)) {
				t.Fatal("activated or replaced damaged identity")
			}
		})
	}
}

func TestDockerIdentityExpired(t *testing.T) {
	resetIdentityEnv(t)
	conf := t.TempDir()
	if err := configureDockerIdentity(conf); err != nil {
		t.Fatal(err)
	}
	if err := validateDockerIdentity(filepath.Join(conf, "identity"), time.Now().AddDate(11, 0, 0)); err == nil {
		t.Fatal("accepted expired identity")
	}
}

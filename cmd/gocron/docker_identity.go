package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

func configureDockerIdentity(conf string) error {
	if os.Getenv("GOCRON_DOCKER_AUTO_TLS") != "1" {
		return nil
	}
	dir := filepath.Join(conf, "identity")
	paths := map[string]string{
		"GOCRON_RPC_TLS_DIR":           filepath.Join(dir, "client"),
		"GOCRON_NODE_BUNDLE_CA_CERT":   filepath.Join(dir, "bundle", "ca.pem"),
		"GOCRON_NODE_BUNDLE_CA_KEY":    filepath.Join(dir, "bundle", "ca.key"),
		"GOCRON_NODE_BUNDLE_CLIENT_CA": filepath.Join(dir, "bundle", "client-ca.pem"),
	}
	supplied := 0
	for k := range paths {
		if os.Getenv(k) != "" {
			supplied++
		}
	}
	switch supplied {
	case len(paths): // Compose manages both trust chains outside the conf volume.
	case 0:
		if err := ensureDockerIdentity(conf, dir); err != nil {
			return err
		}
		for k, v := range paths {
			if err := os.Setenv(k, v); err != nil {
				return err
			}
		}
	default:
		return errors.New("incomplete external RPC and bundle TLS configuration")
	}
	if os.Getenv("GOCRON_NODE_BUNDLE_BUILDER") == "" {
		return os.Setenv("GOCRON_NODE_BUNDLE_BUILDER", "/app/node-bundle-build")
	}
	return nil
}

func ensureDockerIdentity(conf, dir string) error {
	entries, err := os.ReadDir(conf)
	if err != nil {
		return err
	}
	// Only a pristine volume is safe to bootstrap. Even a partial install or
	// interrupted staging directory must not silently receive a replacement CA.
	if len(entries) != 0 {
		if err := validateDockerIdentity(dir, time.Now()); err != nil {
			return err
		}
		// Probe the mount itself; mode bits alone don't detect a read-only volume.
		probe, err := os.MkdirTemp(conf, ".write-check-")
		if err != nil {
			return err
		}
		return os.Remove(probe)
	}
	stage, err := os.MkdirTemp(conf, ".identity-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, sub := range []string{"client", "bundle"} {
		if err := os.Mkdir(filepath.Join(stage, sub), 0700); err != nil {
			return err
		}
	}
	now := time.Now()
	if err := generateDockerIdentity(stage, now); err != nil {
		return err
	}
	if err := validateDockerIdentity(stage, now); err != nil {
		return err
	}
	return os.Rename(stage, dir)
}

type dockerCertificate struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
}

func newDockerCertificate(now time.Time, name string, issuer *dockerCertificate) (*dockerCertificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(10, 0, 0),
		BasicConstraintsValid: true,
	}
	if issuer == nil {
		template.IsCA = true
		template.MaxPathLenZero = true
		template.KeyUsage = x509.KeyUsageCertSign
		issuer = &dockerCertificate{template, key}
	} else {
		template.KeyUsage = x509.KeyUsageDigitalSignature
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer.cert, key.Public(), issuer.key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &dockerCertificate{cert, key}, nil
}

func generateDockerIdentity(dir string, now time.Time) error {
	clientCA, err := newDockerCertificate(now, "GoCron scheduler CA", nil)
	if err != nil {
		return err
	}
	client, err := newDockerCertificate(now, "GoCron scheduler", clientCA)
	if err != nil {
		return err
	}
	serverCA, err := newDockerCertificate(now, "GoCron node CA", nil)
	if err != nil {
		return err
	}
	write := func(path, kind string, der []byte) error {
		data := pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der})
		defer clear(data)
		return os.WriteFile(filepath.Join(dir, path), data, 0600)
	}
	for path, pair := range map[string]*dockerCertificate{
		"bundle/client-ca.pem": clientCA, "client/cert.pem": client, "client/ca.pem": serverCA, "bundle/ca.pem": serverCA,
	} {
		if err := write(path, "CERTIFICATE", pair.cert.Raw); err != nil {
			return err
		}
	}
	// Never persist the client CA key. Only the node CA can sign new leaves.
	for path, pair := range map[string]*dockerCertificate{"client/key.pem": client, "bundle/ca.key": serverCA} {
		der, err := x509.MarshalPKCS8PrivateKey(pair.key)
		if err != nil {
			return err
		}
		defer clear(der)
		if err := write(path, "PRIVATE KEY", der); err != nil {
			return err
		}
	}
	return nil
}

func validateDockerIdentity(dir string, now time.Time) error {
	for _, sub := range []string{".", "client", "bundle"} {
		path := filepath.Join(dir, sub)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
			return fmt.Errorf("expected private writable directory: %s", path)
		}
	}
	files := map[string][]byte{}
	for _, name := range []string{"client/cert.pem", "client/key.pem", "client/ca.pem", "bundle/ca.pem", "bundle/ca.key", "bundle/client-ca.pem"} {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > 128<<10 || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			return fmt.Errorf("expected private writable identity file: %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		defer clear(data)
		block, rest := pem.Decode(data)
		kind := "CERTIFICATE"
		if name == "client/key.pem" || name == "bundle/ca.key" {
			kind = "PRIVATE KEY"
		}
		if block == nil || block.Type != kind || len(block.Headers) != 0 || len(rest) != 0 || !bytes.Equal(data, pem.EncodeToMemory(block)) {
			return fmt.Errorf("invalid identity PEM: %s", name)
		}
		files[name] = data
	}
	if !bytes.Equal(files["client/ca.pem"], files["bundle/ca.pem"]) {
		return errors.New("node CA trust mismatch")
	}
	server, err := tls.X509KeyPair(files["bundle/ca.pem"], files["bundle/ca.key"])
	if err != nil {
		return errors.New("invalid node CA key pair")
	}
	client, err := tls.X509KeyPair(files["client/cert.pem"], files["client/key.pem"])
	if err != nil {
		return errors.New("invalid scheduler key pair")
	}
	block, _ := pem.Decode(files["bundle/client-ca.pem"])
	root, err := x509.ParseCertificate(block.Bytes)
	if err != nil || block.Type != "CERTIFICATE" {
		return errors.New("invalid scheduler CA")
	}
	for _, ca := range []*x509.Certificate{root, server.Leaf} {
		if !ca.IsCA || ca.KeyUsage&x509.KeyUsageCertSign == 0 || !bytes.Equal(ca.RawIssuer, ca.RawSubject) || ca.CheckSignatureFrom(ca) != nil || now.Before(ca.NotBefore) || !now.Before(ca.NotAfter) {
			return errors.New("invalid or expired TLS root")
		}
	}
	if bytes.Equal(root.RawSubjectPublicKeyInfo, server.Leaf.RawSubjectPublicKeyInfo) {
		return errors.New("node and scheduler roots must be distinct")
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	_, err = client.Leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	if err != nil || client.Leaf.IsCA || !now.Before(client.Leaf.NotAfter) {
		return errors.New("invalid or expired scheduler client certificate")
	}
	return nil
}

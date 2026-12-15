package host

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"os"
	"time"

	"github.com/ouqiang/gocron/internal/modules/app"
)

type bundleTLS struct {
	certPEM, keyPEM, clientCAPEM []byte
	expires                      time.Time
}

var errBundleTLSConfig = errors.New("invalid node bundle TLS configuration")

func prepareBundleTLS(now time.Time, target string) (bundleTLS, error) {
	s := app.Setting
	if s == nil || !s.EnableTLS {
		return bundleTLS{}, errBundleTLSConfig
	}
	signerPEM, err := readBundleTLSFile(os.Getenv("GOCRON_NODE_BUNDLE_CA_CERT"))
	if err != nil {
		return bundleTLS{}, err
	}
	_, _, signerCerts, err := parseBundleRoots(signerPEM)
	if err != nil || len(signerCerts) != 1 {
		return bundleTLS{}, errBundleTLSConfig
	}
	issuer := signerCerts[0]
	// The bundle issuer must be a dedicated root, not the scheduler's CA.
	if !bytes.Equal(issuer.RawIssuer, issuer.RawSubject) || issuer.CheckSignatureFrom(issuer) != nil {
		return bundleTLS{}, errBundleTLSConfig
	}
	signerKeyPEM, err := readBundleTLSFile(os.Getenv("GOCRON_NODE_BUNDLE_CA_KEY"))
	if err != nil {
		return bundleTLS{}, err
	}
	defer clear(signerKeyPEM)
	issuerPair, err := tls.X509KeyPair(signerPEM, signerKeyPEM)
	if err != nil {
		return bundleTLS{}, errBundleTLSConfig
	}
	issuerKey, ok := issuerPair.PrivateKey.(crypto.Signer)
	if !ok {
		return bundleTLS{}, errBundleTLSConfig
	}
	clientData, err := readBundleTLSFile(os.Getenv("GOCRON_NODE_BUNDLE_CLIENT_CA"))
	if err != nil {
		return bundleTLS{}, err
	}
	clientRoots, clientPEM, clientCAs, err := parseBundleRoots(clientData)
	if err != nil {
		return bundleTLS{}, err
	}
	for _, ca := range clientCAs {
		if bytes.Equal(ca.RawSubjectPublicKeyInfo, issuer.RawSubjectPublicKeyInfo) {
			return bundleTLS{}, errBundleTLSConfig
		}
	}
	// Verify that the deployed scheduler's public client certificate is actually
	// allowed by the public trust configuration shipped to the nodes. No client
	// key is read or included in the archive.
	clientCerts, err := readBundleTLSFile(s.CertFile)
	if err != nil || verifyBundleSchedulerClient(now, clientRoots, clientCerts) != nil {
		return bundleTLS{}, errBundleTLSConfig
	}
	outgoingCA, err := readBundleTLSFile(s.CAFile)
	if err != nil {
		return bundleTLS{}, err
	}
	outgoingRoots, _, _, err := parseBundleRoots(outgoingCA)
	if err != nil {
		return bundleTLS{}, err
	}
	leaf, err := issueBundleCertificate(now, target, issuer, issuerKey)
	if err != nil {
		return bundleTLS{}, err
	}
	certs, err := parseBundleCertificates(leaf.certPEM)
	if err != nil {
		clear(leaf.keyPEM)
		return bundleTLS{}, err
	}
	if _, err := certs[0].Verify(x509.VerifyOptions{Roots: outgoingRoots, DNSName: target, CurrentTime: now}); err != nil {
		clear(leaf.keyPEM)
		return bundleTLS{}, errBundleTLSConfig
	}
	leaf.clientCAPEM = clientPEM
	return leaf, nil
}

func readBundleTLSFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errBundleTLSConfig
	}
	defer f.Close()
	info, err := f.Stat()
	const maxTLSFileSize = 128 << 10
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxTLSFileSize {
		return nil, errBundleTLSConfig
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTLSFileSize+1))
	if err != nil || len(data) == 0 || len(data) > maxTLSFileSize {
		clear(data)
		return nil, errBundleTLSConfig
	}
	return data, nil
}

func parseBundleCertificates(data []byte) ([]*x509.Certificate, error) {
	var certs []*x509.Certificate
	for data = bytes.TrimSpace(data); len(data) != 0; data = bytes.TrimSpace(data) {
		if !bytes.HasPrefix(data, []byte("-----BEGIN CERTIFICATE-----")) {
			return nil, errBundleTLSConfig
		}
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return nil, errBundleTLSConfig
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, errBundleTLSConfig
		}
		certs = append(certs, cert)
		data = rest
	}
	if len(certs) == 0 {
		return nil, errBundleTLSConfig
	}
	return certs, nil
}

func parseBundleRoots(data []byte) (*x509.CertPool, []byte, []*x509.Certificate, error) {
	certs, err := parseBundleCertificates(data)
	if err != nil {
		return nil, nil, nil, err
	}
	pool := x509.NewCertPool()
	var publicData []byte
	for _, cert := range certs {
		if !cert.IsCA || !cert.BasicConstraintsValid || cert.KeyUsage != 0 && cert.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, nil, nil, errBundleTLSConfig
		}
		pool.AddCert(cert)
		// Reconstruct public-only PEM; never send bytes copied directly from disk.
		publicData = append(publicData, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})...)
	}
	return pool, publicData, certs, nil
}

func verifyBundleSchedulerClient(now time.Time, pool *x509.CertPool, data []byte) error {
	certs, err := parseBundleCertificates(data)
	if err != nil || certs[0].IsCA {
		return errBundleTLSConfig
	}
	intermediates := x509.NewCertPool()
	for _, cert := range certs[1:] {
		intermediates.AddCert(cert)
	}
	_, err = certs[0].Verify(x509.VerifyOptions{Roots: pool, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, CurrentTime: now})
	return err
}

func issueBundleCertificate(now time.Time, target string, issuer *x509.Certificate, issuerKey crypto.Signer) (bundleTLS, error) {
	if !validBundleTarget(target) || !issuer.IsCA || !issuer.BasicConstraintsValid || issuer.KeyUsage&x509.KeyUsageCertSign == 0 || now.Before(issuer.NotBefore) || !now.Before(issuer.NotAfter) {
		return bundleTLS{}, errBundleTLSConfig
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return bundleTLS{}, err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return bundleTLS{}, err
	}
	serial.Add(serial, big.NewInt(1))
	notBefore := now.Add(-5 * time.Minute)
	if issuer.NotBefore.After(notBefore) {
		notBefore = issuer.NotBefore
	}
	notAfter := now.Add(365 * 24 * time.Hour)
	if issuer.NotAfter.Before(notAfter) {
		notAfter = issuer.NotAfter
	}
	template := &x509.Certificate{
		SerialNumber: serial, NotBefore: notBefore, NotAfter: notAfter,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(target); ip != nil {
		template.IPAddresses = []net.IP{ip}
	} else {
		template.DNSNames = []string{target}
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, issuer, key.Public(), issuerKey)
	if err != nil {
		return bundleTLS{}, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return bundleTLS{}, err
	}
	defer clear(keyDER)
	return bundleTLS{
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}),
		expires: notAfter,
	}, nil
}

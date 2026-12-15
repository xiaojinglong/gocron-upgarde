package auth

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"strconv"
	"time"
)

// MaxStandaloneNodeSize limits the JSON accepted over builder stdin.
const MaxStandaloneNodeSize = 1 << 20

var errStandaloneNode = errors.New("invalid standalone node configuration")

// StandaloneNode is a per-node identity provisioned at build time. The server
// certificate and private key belong to this node; ClientCAPEM is public only.
type StandaloneNode struct {
	ID          int64  `json:"id"`
	Port        int    `json:"port"`
	Key         string `json:"key"`
	CertPEM     string `json:"cert_pem"`
	KeyPEM      string `json:"key_pem"`
	ClientCAPEM string `json:"client_ca_pem"`
}

// ParseStandaloneNode rejects unknown or duplicate fields and extra values
// without reporting any contents of the provisioned identity.
func ParseStandaloneNode(data []byte) (StandaloneNode, error) {
	var cfg StandaloneNode
	if len(data) > MaxStandaloneNodeSize {
		return cfg, errStandaloneNode
	}
	fields := map[string]any{
		"id": &cfg.ID, "port": &cfg.Port, "key": &cfg.Key,
		"cert_pem": &cfg.CertPEM, "key_pem": &cfg.KeyPEM, "client_ca_pem": &cfg.ClientCAPEM,
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return StandaloneNode{}, errStandaloneNode
	}
	for dec.More() {
		tok, err := dec.Token()
		name, _ := tok.(string)
		field, ok := fields[name]
		if err != nil || !ok || dec.Decode(field) != nil {
			return StandaloneNode{}, errStandaloneNode
		}
		delete(fields, name)
	}
	if tok, err := dec.Token(); len(fields) != 0 || err != nil || tok != json.Delim('}') {
		return StandaloneNode{}, errStandaloneNode
	}
	if _, err := dec.Token(); err != io.EOF {
		return StandaloneNode{}, errStandaloneNode
	}
	return cfg, nil
}

// ServerConfig creates a static verifier and mandatory mTLS configuration in
// memory. It requires no transport, files, or persisted rotation state.
func (cfg StandaloneNode) ServerConfig() (string, *tls.Config, *CommandVerifier, error) {
	invalid := func() (string, *tls.Config, *CommandVerifier, error) {
		return "", nil, nil, errStandaloneNode
	}
	const maxPEMSize = 128 << 10
	if cfg.Port < 1 || cfg.Port > 65535 || len(cfg.CertPEM) > maxPEMSize || len(cfg.KeyPEM) > maxPEMSize || len(cfg.ClientCAPEM) > maxPEMSize {
		return invalid()
	}
	verifier, err := NewCommandVerifier(cfg.ID, cfg.Key)
	if err != nil {
		return invalid()
	}
	certs, ok := parseStandaloneCertificates(cfg.CertPEM)
	if !ok || certs[0].IsCA {
		return invalid()
	}
	keyBlock, rest := nextPEM(bytes.TrimSpace([]byte(cfg.KeyPEM)))
	if keyBlock == nil || len(bytes.TrimSpace(rest)) != 0 {
		return invalid()
	}
	pair, err := tls.X509KeyPair([]byte(cfg.CertPEM), []byte(cfg.KeyPEM))
	if err != nil {
		return invalid()
	}
	now := time.Now()
	leaf := certs[0]
	if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) || len(leaf.DNSNames)+len(leaf.IPAddresses) == 0 {
		return invalid()
	}
	if len(leaf.ExtKeyUsage)+len(leaf.UnknownExtKeyUsage) != 0 {
		allowed := false
		for _, usage := range leaf.ExtKeyUsage {
			allowed = allowed || usage == x509.ExtKeyUsageServerAuth || usage == x509.ExtKeyUsageAny
		}
		if !allowed {
			return invalid()
		}
	}
	// Never fall back to the system trust store or accept non-public PEM data.
	roots := x509.NewCertPool()
	clientCerts, ok := parseStandaloneCertificates(cfg.ClientCAPEM)
	if !ok {
		return invalid()
	}
	usableRoot := false
	for _, cert := range clientCerts {
		if !cert.IsCA || !cert.BasicConstraintsValid || (cert.KeyUsage != 0 && cert.KeyUsage&x509.KeyUsageCertSign == 0) || bytes.Equal(cert.RawSubjectPublicKeyInfo, leaf.RawSubjectPublicKeyInfo) {
			return invalid()
		}
		roots.AddCert(cert)
		usableRoot = usableRoot || !now.Before(cert.NotBefore) && now.Before(cert.NotAfter)
	}
	if !usableRoot {
		return invalid()
	}
	return net.JoinHostPort("", strconv.Itoa(cfg.Port)), &tls.Config{
		MinVersion: tls.VersionTLS12, ClientAuth: tls.RequireAndVerifyClientCert,
		Certificates: []tls.Certificate{pair}, ClientCAs: roots,
		// Ensure every new connection verifies the client certificate anew.
		SessionTicketsDisabled: true,
	}, verifier, nil
}

func parseStandaloneCertificates(data string) ([]*x509.Certificate, bool) {
	var certs []*x509.Certificate
	for remaining := bytes.TrimSpace([]byte(data)); len(remaining) > 0; {
		block, rest := nextPEM(remaining)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, false
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, false
		}
		certs = append(certs, cert)
		remaining = bytes.TrimSpace(rest)
	}
	return certs, len(certs) > 0
}

// pem.Decode silently skips a malformed block and leading text. Provisioned
// TLS material must instead consist entirely of the expected PEM blocks.
func nextPEM(data []byte) (*pem.Block, []byte) {
	const begin = "-----BEGIN "
	if !bytes.HasPrefix(data, []byte(begin)) {
		return nil, nil
	}
	block, rest := pem.Decode(data)
	if block == nil || len(block.Headers) != 0 || bytes.Contains(data[len(begin):len(data)-len(rest)], []byte(begin)) {
		return nil, nil
	}
	return block, rest
}

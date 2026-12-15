package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedNodeDoesNotFallBackToFileMode(t *testing.T) {
	if compiledStandaloneNode != "" {
		t.Fatal("ordinary node build contains a standalone identity")
	}
	if _, _, _, err := loadStandaloneNode(`{"id":17,"port":5921}`); err == nil {
		t.Fatal("partial embedded identity must prevent startup")
	}
}

func TestLoadNodeVerifier(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	idFile := filepath.Join(dir, "id")
	key := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if err := os.WriteFile(keyFile, []byte(key+"\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(idFile, []byte("15\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id, idFile, keyFile string
		ok                  bool
	}{
		{"15", "", keyFile, true},
		{"", idFile, keyFile, true},
		{"15", idFile, keyFile, false},
		{"0", "", keyFile, false},
		{"", "", keyFile, false},
		{"15", "", "", false},
		{"15", "", filepath.Join(dir, "missing"), false},
	} {
		v, err := loadNodeVerifier(tc.id, tc.idFile, tc.keyFile)
		if (err == nil && v != nil) != tc.ok {
			t.Errorf("startup configuration (id=%q, idFile=%t, keyFile=%t) success=%t; want %t", tc.id, tc.idFile != "", tc.keyFile != "", err == nil, tc.ok)
		}
	}
	if err := os.WriteFile(keyFile, []byte(strings.Repeat("a", 4096)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadNodeVerifier("15", "", keyFile); err == nil {
		t.Fatal("accepted oversized key file")
	}
}

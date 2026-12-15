package models

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const nodeKeyTestStorageSecret = "synthetic-persistent-root-for-model-tests"

func TestNodeKeyCiphertextAuthenticatesHostAndRoot(t *testing.T) {
	key := bytes.Repeat([]byte{13}, 32)
	aead, err := nodeKeyAEAD(nodeKeyTestStorageSecret)
	if err != nil {
		t.Fatal(err)
	}
	first, err := sealNodeKey(1, aead, key)
	if err != nil {
		t.Fatal(err)
	}
	second, err := sealNodeKey(1, aead, key)
	if err != nil || second == first || strings.Contains(first, base64.RawURLEncoding.EncodeToString(key)) {
		t.Fatal("key should be encrypted with a fresh nonce")
	}
	got, err := openNodeKey(1, nodeKeyTestStorageSecret, first)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatal("same host and root cannot open the key")
	}
	for _, tc := range []struct {
		id         int16
		root       string
		ciphertext string
	}{
		{2, nodeKeyTestStorageSecret, first},
		{1, "different-root", first},
		{1, "", first},
		{1, nodeKeyTestStorageSecret, first[:len(first)-2] + "!"},
	} {
		if got, err := openNodeKey(tc.id, tc.root, tc.ciphertext); err == nil || got != nil {
			t.Fatal("accepted mismatched host, root or malformed ciphertext")
		}
	}
}

func TestHostJSONOmitsNodeKeyCiphertext(t *testing.T) {
	host := Host{Id: 1, NodeKeyCiphertext: "not-for-serialization"}
	out, err := json.Marshal(&host)
	if err != nil || strings.Contains(string(out), "not-for-serialization") || strings.Contains(string(out), "ciphertext") {
		t.Fatal("host JSON disclosed key material")
	}
}

func TestPreparedNodeKeyCommitsOnlyAfterPackaging(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	var key [32]byte
	copy(key[:], bytes.Repeat([]byte{99}, len(key)))
	host := Host{Name: "bundle-node", Alias: "bundle"}
	packagingErr := errors.New("could not finish archive")
	observeID := func(id int16) {
		if id <= 0 || host.Id != 0 {
			t.Fatalf("expected newly assigned uncommitted id, got %d (host id %d)", id, host.Id)
		}
	}
	if err := host.CreateWithPreparedNodeKey(nodeKeyTestStorageSecret, key, func(id int16) error {
		observeID(id)
		return packagingErr
	}); !errors.Is(err, packagingErr) {
		t.Fatalf("wanted package failure, got %v", err)
	}
	if count, err := engine.Where("name = ?", host.Name).Count(&Host{}); err != nil || count != 0 || host.Id != 0 {
		t.Fatalf("failed package left host behind: count=%d id=%d error=%v", count, host.Id, err)
	}
	if err := host.CreateWithPreparedNodeKey(nodeKeyTestStorageSecret, key, func(id int16) error {
		observeID(id)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, actual, err := LookupHostNodeTarget(int(host.Id), nodeKeyTestStorageSecret)
	if err != nil || !bytes.Equal(actual, key[:]) {
		t.Fatalf("could not retrieve matching encrypted node key: %v", err)
	}
}

func TestNodeKeySchemaAndLifecycle(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	table := engine.Quote(engine.TableName(&Host{}))
	if _, err := engine.Exec("ALTER TABLE " + table + " DROP COLUMN node_key_ciphertext"); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Exec("INSERT INTO "+table+" (name) VALUES (?)", "legacy"); err != nil {
		t.Fatal(err)
	}
	migration := new(Migration)
	for range 2 {
		if err := migration.EnsureNodeKeySchema(engine); err != nil {
			t.Fatal(err)
		}
	}
	var legacy Host
	if found, err := engine.Where("name = ?", "legacy").Get(&legacy); err != nil || !found {
		t.Fatalf("cannot read migrated host: %v", err)
	}
	if _, key, err := LookupHostNodeTarget(int(legacy.Id), nodeKeyTestStorageSecret); !errors.Is(err, ErrHostNodeKeyUnprovisioned) || key != nil {
		t.Fatal("a legacy host was unexpectedly provisioned")
	}
	if initial, err := RotateHostNodeKey(int(legacy.Id), nodeKeyTestStorageSecret); err != nil || initial == "" {
		t.Fatalf("cannot provision legacy host: %v", err)
	}
	if _, err := (&Host{Name: "missing-storage-root"}).CreateWithNodeKey(""); !errors.Is(err, ErrNodeKeyStorageUnavailable) {
		t.Fatalf("expected safe failure when no persisted root exists: %v", err)
	}
	if count, err := engine.Where("name = ?", "missing-storage-root").Count(&Host{}); err != nil || count != 0 {
		t.Fatalf("invalid configuration left a host behind: %v", err)
	}
	host := Host{Name: "node", Alias: "new"}
	first, err := host.CreateWithNodeKey(nodeKeyTestStorageSecret)
	if err != nil || host.Id <= 0 {
		t.Fatalf("cannot create host with key: %v", err)
	}
	assertLookup := func(want string) {
		t.Helper()
		target, raw, err := LookupHostNodeTarget(int(host.Id), nodeKeyTestStorageSecret)
		if err != nil || target == nil || target.Id != host.Id || target.Name != host.Name || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != want {
			t.Fatalf("fresh lookup did not resolve current key and target: %v", err)
		}
	}
	assertLookup(first)
	second, err := RotateHostNodeKey(int(host.Id), nodeKeyTestStorageSecret)
	if err != nil || second == first {
		t.Fatalf("rotation didn't return a fresh key: %v", err)
	}
	assertLookup(second)
	var persisted Host
	if found, err := engine.ID(host.Id).Get(&persisted); err != nil || !found || persisted.NodeKeyCiphertext == "" || strings.Contains(persisted.NodeKeyCiphertext, second) {
		t.Fatalf("rotated key wasn't encrypted at rest: %v", err)
	}
	if _, err := engine.ID(host.Id).Delete(&Host{}); err != nil {
		t.Fatal(err)
	}
	if key, err := RotateHostNodeKey(int(host.Id), nodeKeyTestStorageSecret); !errors.Is(err, ErrHostNodeNotFound) || key != "" {
		t.Fatal("rotation succeeded for a deleted host")
	}
}

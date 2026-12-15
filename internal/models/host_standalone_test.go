package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestStandaloneGraceJSON(t *testing.T) {
	h := Host{NodeCertFingerprint: "private", PreviousNodeCertFingerprint: "private", PreviousNodeKeyCiphertext: "private", GraceUntil: 123, NodeKeyRotationGeneration: 4}
	out, err := json.Marshal(h)
	if err != nil || bytes.Contains(out, []byte("private")) || !bytes.Contains(out, []byte(`"grace_until":123`)) || !bytes.Contains(out, []byte(`"grace_generation":4`)) {
		t.Fatal("unexpected grace JSON fields")
	}
}

func TestStandaloneReplacementCommitsOnlyAfterBuild(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	h := Host{Name: "standalone.example", Port: 5921, StandalonePlatform: "linux-amd64", NodeCertFingerprint: strings.Repeat("cd", 32)}
	old, next := [32]byte{1}, [32]byte{2}
	if err := h.CreateWithPreparedNodeKey(nodeKeyTestStorageSecret, old, nil); err != nil {
		t.Fatal(err)
	}
	id := int(h.Id)
	state, err := GetStandaloneHost(id)
	if err != nil {
		t.Fatal(err)
	}
	assertKey := func(want [32]byte) {
		t.Helper()
		_, key, err := LookupHostNodeTarget(id, nodeKeyTestStorageSecret)
		if err != nil || !bytes.Equal(key, want[:]) {
			t.Fatal("unexpected active credential")
		}
	}
	buildErr := errors.New("build failed")
	fp := strings.Repeat("ab", 32)
	if err := state.ReplaceNodeKeyWithGrace(t.Context(), nodeKeyTestStorageSecret, next, fp, false, func() error { return buildErr }); !errors.Is(err, buildErr) {
		t.Fatalf("want build failure, got %v", err)
	}
	assertKey(old)
	canceled, cancel := context.WithCancel(t.Context())
	if err := state.ReplaceNodeKeyWithGrace(canceled, nodeKeyTestStorageSecret, next, fp, false, func() error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("want canceled replacement, got %v", err)
	}
	assertKey(old)
	if err := state.ReplaceNodeKeyWithGrace(t.Context(), nodeKeyTestStorageSecret, next, fp, false, func() error { assertKey(old); return nil }); err != nil {
		t.Fatal(err)
	}
	assertKey(next)
	current, _, err := LookupHostNodeTarget(id, nodeKeyTestStorageSecret)
	if err != nil || current.NodeCertFingerprint != fp || current.PreviousNodeCertFingerprint != h.NodeCertFingerprint || current.PreviousNodeKeyCiphertext != "" {
		t.Fatal("created node fingerprint not retained through replacement")
	}
	if err := state.ReplaceNodeKeyWithGrace(t.Context(), nodeKeyTestStorageSecret, old, fp, true, func() error { return nil }); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatalf("stale build did not conflict: %v", err)
	}
	if key, err := RotateHostNodeKey(id, nodeKeyTestStorageSecret); key != "" || !errors.Is(err, ErrStandaloneIdentityRequired) {
		t.Fatalf("offline key API accepted standalone host: %v", err)
	}
	if _, err := BeginHostNodeKeyRotation(id, nodeKeyTestStorageSecret); !errors.Is(err, ErrStandaloneIdentityRequired) {
		t.Fatalf("online rotation accepted standalone host: %v", err)
	}
	if key, err := ProvisionHostNodeKey(id, nodeKeyTestStorageSecret); key != "" || !errors.Is(err, ErrStandaloneIdentityRequired) {
		t.Fatalf("manual issuance accepted standalone host: %v", err)
	}
	if _, err := (&Host{Name: h.Name, Port: h.Port + 1}).UpdateBean(h.Id); !errors.Is(err, ErrStandaloneIdentityRequired) {
		t.Fatalf("standalone port update was not rejected: %v", err)
	}
	if _, err := (&Host{Name: h.Name, Port: h.Port, Alias: "updated"}).UpdateBean(h.Id); err != nil {
		t.Fatalf("standalone metadata edit did not succeed: %v", err)
	}
	var actual Host
	if err := actual.Find(id); err != nil || actual.Alias != "updated" || actual.Port != h.Port || actual.StandalonePlatform != h.StandalonePlatform {
		t.Fatalf("unexpected host after metadata edit: %v", err)
	}
}

func TestStandaloneSchemaAddsDefaultWithoutChangingLegacyHost(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	table := engine.Quote(engine.TableName(&Host{}))
	for _, column := range []string{standalonePlatformColumn, "node_cert_fingerprint", "previous_node_cert_fingerprint", "previous_node_key_ciphertext", "grace_until"} {
		if _, err := engine.Exec("ALTER TABLE " + table + " DROP COLUMN " + column); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := engine.Exec("INSERT INTO "+table+" (name) VALUES (?)", "legacy"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := new(Migration).EnsureStandaloneHostSchema(engine); err != nil {
			t.Fatal(err)
		}
	}
	var h Host
	if found, err := engine.Where("name = ?", "legacy").Get(&h); err != nil || !found || h.StandalonePlatform != "" || h.NodeCertFingerprint != "" || h.GraceUntil != 0 {
		t.Fatalf("legacy host mode changed: %v", err)
	}
}

func TestStandaloneGraceLifecycle(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	const secret = nodeKeyTestStorageSecret
	h := Host{Name: "node", Port: 5921, StandalonePlatform: "linux-amd64"}
	if err := h.CreateWithPreparedNodeKey(secret, [32]byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	id := int(h.Id)
	load := func() Host {
		t.Helper()
		var got Host
		if err := got.Find(id); err != nil {
			t.Fatal(err)
		}
		return got
	}
	replace := func(key byte, fp string, immediate bool) error {
		state, err := GetStandaloneHost(id)
		if err != nil {
			t.Fatal(err)
		}
		return state.ReplaceNodeKeyWithGrace(t.Context(), secret, [32]byte{key}, fp, immediate, func() error { return nil })
	}
	assertCleared := func(generation int64) {
		t.Helper()
		got := load()
		if got.GraceUntil != 0 || got.PreviousNodeKeyCiphertext != "" || got.PreviousNodeCertFingerprint != "" || got.NodeKeyRotationGeneration != generation {
			t.Fatal("grace state not cleared")
		}
		if _, key, err := LookupPreviousStandaloneTarget(id, generation, secret); err == nil || key != nil {
			t.Fatal("previous key still accessible")
		}
	}
	fp2, fp3 := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	if err := replace(2, "", false); err == nil {
		t.Fatal("missing fingerprint accepted")
	}
	before := time.Now().Add(time.Hour).Unix()
	if err := replace(2, fp2, false); err != nil {
		t.Fatal(err)
	}
	got := load()
	if got.NodeCertFingerprint != fp2 || got.GraceUntil < before || got.GraceUntil > time.Now().Add(time.Hour).Unix() {
		t.Fatal("unexpected replacement state")
	}
	prev, key, err := LookupPreviousStandaloneTarget(id, 1, secret)
	if err != nil || len(key) != 32 || key[0] != 1 || prev.PreviousNodeCertFingerprint != "" || prev.PreviousNodeKeyCiphertext != "" {
		t.Fatal("missing legacy fallback")
	}
	if n, err := CleanupExpiredStandaloneGrace(); err != nil || n != 0 {
		t.Fatal("cleaned live grace")
	}
	if err := replace(3, fp3, false); !errors.Is(err, ErrStandaloneGraceActive) {
		t.Fatal("overlapping grace accepted")
	}
	if err := EndStandaloneGrace(id, 1); err != nil {
		t.Fatal(err)
	}
	assertCleared(1)
	if err := replace(3, fp3, false); err != nil {
		t.Fatal(err)
	}
	if err := EndStandaloneGrace(id, 1); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatal("stale early end accepted")
	}
	if _, key, err := LookupPreviousStandaloneTarget(id, 1, secret); err == nil || key != nil {
		t.Fatal("stale generation returned key")
	}
	prev, key, err = LookupPreviousStandaloneTarget(id, 2, secret)
	if err != nil || len(key) != 32 || key[0] != 2 || prev.PreviousNodeCertFingerprint != fp2 {
		t.Fatal("missing pinned fallback")
	}
	if err := replace(4, fp2, true); err != nil {
		t.Fatal(err)
	}
	assertCleared(3)
	if err := replace(5, fp3, false); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Table(&Host{}).ID(id).Update(map[string]any{"grace_until": time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	if _, key, err := LookupPreviousStandaloneTarget(id, 4, secret); err == nil || key != nil {
		t.Fatal("expired fallback accepted before cleanup")
	}
	if n, err := CleanupExpiredStandaloneGrace(); err != nil || n != 1 {
		t.Fatal("expired grace not cleaned")
	}
	assertCleared(4)
	if _, key, err := LookupHostNodeTarget(id, secret); err != nil || len(key) != 32 || key[0] != 5 {
		t.Fatal("cleanup changed active key")
	}
}

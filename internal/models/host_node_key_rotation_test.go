package models

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
)

func TestHostNodeKeyRotationResumesAndFencesStaleTransitions(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	host := &Host{Name: "node", Port: 5921}
	initial, err := host.CreateWithNodeKey(nodeKeyTestStorageSecret)
	if err != nil {
		t.Fatal(err)
	}
	id := int(host.Id)
	start := func() *HostNodeKeyRotation {
		t.Helper()
		rotation, err := BeginHostNodeKeyRotation(id, nodeKeyTestStorageSecret)
		if err != nil {
			t.Fatal(err)
		}
		return rotation
	}
	lookup := func(want string) {
		t.Helper()
		_, key, err := LookupHostNodeTarget(id, nodeKeyTestStorageSecret)
		if err != nil || base64.RawURLEncoding.EncodeToString(key) != want {
			t.Fatalf("unexpected scheduler signing key: %v", err)
		}
	}
	first := start()
	resume := start()
	if replacement, err := RotateHostNodeKey(id, nodeKeyTestStorageSecret); !errors.Is(err, ErrHostNodeKeyRotationConflict) || replacement != "" {
		t.Fatalf("offline overwrite bypassed a pending rotation: %v", err)
	}
	next := base64.RawURLEncoding.EncodeToString(first.NextKey)
	if first.Generation != 1 || first.Promoted || len(first.NextKey) != 32 || initial == next ||
		base64.RawURLEncoding.EncodeToString(first.ActiveKey) != initial || !bytes.Equal(first.NextKey, resume.NextKey) ||
		first.Generation != resume.Generation || resume.Promoted {
		t.Fatal("begin did not durably reuse a distinct next key")
	}
	var actual Host
	if err := actual.Find(id); err != nil || !actual.HasPendingNodeKeyRotation || actual.PendingNodeKeyCiphertext == "" ||
		strings.Contains(actual.PendingNodeKeyCiphertext, next) {
		t.Fatalf("pending state was not encrypted and visible as a boolean: %v", err)
	}
	for _, value := range []any{actual, first} {
		out, err := json.Marshal(value)
		if err != nil || strings.Contains(string(out), actual.PendingNodeKeyCiphertext) || strings.Contains(string(out), "NextKey") || strings.Contains(string(out), "ActiveKey") {
			t.Fatal("JSON disclosed rotation key state")
		}
	}
	if err := first.Finish(); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatalf("preparation could be finished before promotion: %v", err)
	}
	lookup(initial)
	if _, err := (&Host{Name: "new-endpoint", Port: host.Port}).UpdateBean(host.Id); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatalf("endpoint changed while pending: %v", err)
	}
	if _, err := (&Host{Name: host.Name, Port: host.Port, Remark: "metadata edit"}).UpdateBean(host.Id); err != nil {
		t.Fatalf("metadata edit failed during pending rotation: %v", err)
	}
	if err := first.Promote(); err != nil {
		t.Fatal(err)
	}
	lookup(next)
	promoted := start()
	if !promoted.Promoted || promoted.Generation != first.Generation || !bytes.Equal(promoted.ActiveKey, first.NextKey) || !bytes.Equal(promoted.NextKey, first.NextKey) {
		t.Fatal("resume after promotion did not retain the same commit key")
	}
	if err := resume.Promote(); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatalf("stale preparation promoted twice: %v", err)
	}
	if err := promoted.Finish(); err != nil {
		t.Fatal(err)
	}
	if replacement, err := RotateHostNodeKey(id, nodeKeyTestStorageSecret); !errors.Is(err, ErrHostNodeKeyRotationConflict) || replacement != "" {
		t.Fatalf("offline overwrite bypassed a completed online generation: %v", err)
	}
	lookup(next)
	actual = Host{}
	if err := actual.Find(id); err != nil || actual.HasPendingNodeKeyRotation || actual.PendingNodeKeyCiphertext != "" {
		t.Fatalf("pending state was not cleared after finish: %v", err)
	}
	if _, err := (&Host{Name: "new-endpoint", Port: host.Port}).UpdateBean(host.Id); err != nil {
		t.Fatalf("endpoint edit failed after finishing: %v", err)
	}
	second := start()
	if second.Generation != first.Generation+1 || second.Promoted || bytes.Equal(second.NextKey, first.NextKey) {
		t.Fatal("new rotation did not advance generation and create a new key")
	}
	if err := promoted.Finish(); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatalf("stale commit cleared a different pending generation: %v", err)
	}
	lookup(next)
}

func TestNodeKeyRotationMigrationAndInitialProvisioning(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	table := engine.Quote(engine.TableName(&Host{}))
	for _, column := range []string{"pending_node_key_ciphertext", "node_key_rotation_generation"} {
		if _, err := engine.Exec("ALTER TABLE " + table + " DROP COLUMN " + engine.Quote(column)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := engine.Exec("INSERT INTO "+table+" (name) VALUES (?)", "legacy"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := (&Migration{}).EnsureNodeKeyRotationSchema(engine); err != nil {
			t.Fatal(err)
		}
	}
	var legacy Host
	if found, err := engine.Where("name = ?", "legacy").Get(&legacy); err != nil || !found {
		t.Fatalf("could not find migrated legacy node: %v", err)
	}
	id := int(legacy.Id)
	if _, err := BeginHostNodeKeyRotation(id, nodeKeyTestStorageSecret); !errors.Is(err, ErrHostNodeKeyUnprovisioned) {
		t.Fatalf("unprovisioned node incorrectly started online rotation: %v", err)
	}
	first, err := ProvisionHostNodeKey(id, nodeKeyTestStorageSecret)
	if err != nil || first == "" {
		t.Fatalf("could not provision legacy node: %v", err)
	}
	if second, err := ProvisionHostNodeKey(id, nodeKeyTestStorageSecret); !errors.Is(err, ErrHostNodeKeyRotationConflict) || second != "" {
		t.Fatalf("repeat manual provisioning was not fenced: %v", err)
	}
	_, key, err := LookupHostNodeTarget(id, nodeKeyTestStorageSecret)
	if err != nil || base64.RawURLEncoding.EncodeToString(key) != first {
		t.Fatalf("initial credential changed: %v", err)
	}
}

func TestHostNodeKeyRotationConcurrentBeginReusesWinner(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	host := &Host{Name: "node"}
	if _, err := host.CreateWithNodeKey(nodeKeyTestStorageSecret); err != nil {
		t.Fatal(err)
	}
	const starters = 8
	var wg sync.WaitGroup
	var results [starters]*HostNodeKeyRotation
	var errs [starters]error
	ready := make(chan struct{})
	for i := range results {
		wg.Go(func() {
			<-ready
			results[i], errs[i] = BeginHostNodeKeyRotation(int(host.Id), nodeKeyTestStorageSecret)
		})
	}
	close(ready)
	wg.Wait()
	for i, result := range results {
		if errs[i] != nil || result == nil || result.Generation != 1 || !bytes.Equal(results[0].NextKey, result.NextKey) {
			t.Fatalf("concurrent begin %d did not get the same saved generation: %v", i, errs[i])
		}
	}
}

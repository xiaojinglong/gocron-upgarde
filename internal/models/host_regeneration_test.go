package models

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRegenerateProgramConvertsProvisionedOrdinaryHost(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	const secret = nodeKeyTestStorageSecret
	ordinary := Host{Name: "ordinary.example", Port: 5921}
	if err := ordinary.CreateWithPreparedNodeKey(secret, [32]byte{1}, nil); err != nil {
		t.Fatal(err)
	}
	id := int(ordinary.Id)
	state, err := GetRegeneratableHost(id)
	if err != nil {
		t.Fatal(err)
	}
	next := [32]byte{2}
	fp := strings.Repeat("ab", 32)
	buildErr := errors.New("build failed")
	if err := state.RegenerateProgramWithGrace(t.Context(), secret, next, fp, "linux-amd64", false, func() error { return buildErr }); !errors.Is(err, buildErr) {
		t.Fatalf("want build failure, got %v", err)
	}
	var got Host
	if err := got.Find(id); err != nil || got.StandalonePlatform != "" || got.GraceUntil != 0 || got.NodeCertFingerprint != "" {
		t.Fatalf("failed build changed host: %+v err=%v", got, err)
	}
	if err := state.RegenerateProgramWithGrace(t.Context(), secret, next, fp, "linux-invalid", false, func() error { return nil }); err == nil {
		t.Fatal("invalid platform accepted")
	}
	canceled, cancel := context.WithCancel(t.Context())
	if err := state.RegenerateProgramWithGrace(canceled, secret, next, fp, "linux-amd64", false, func() error { cancel(); return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("want canceled request, got %v", err)
	}
	before := time.Now().Unix()
	if err := state.RegenerateProgramWithGrace(t.Context(), secret, next, fp, "linux-amd64", false, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	got = Host{}
	if err := got.Find(id); err != nil {
		t.Fatal(err)
	}
	if got.StandalonePlatform != "linux-amd64" || got.NodeCertFingerprint != fp || got.PreviousNodeCertFingerprint != "" ||
		got.GraceUntil < before+3595 || got.GraceUntil > time.Now().Add(time.Hour).Unix() {
		t.Fatalf("unexpected conversion state: %+v", got)
	}
	previous, oldKey, err := LookupPreviousStandaloneTarget(id, got.NodeKeyRotationGeneration, secret)
	if err != nil || len(oldKey) != 32 || oldKey[0] != 1 || previous.PreviousNodeCertFingerprint != "" {
		t.Fatalf("legacy previous identity missing: %v", err)
	}
	clear(oldKey)
	_, newKey, err := LookupHostNodeTarget(id, secret)
	if err != nil || len(newKey) != 32 || newKey[0] != 2 {
		t.Fatalf("new key missing: %v", err)
	}
	clear(newKey)
	if err := state.RegenerateProgramWithGrace(t.Context(), secret, next, fp, "linux-amd64", true, func() error { return nil }); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatalf("stale conversion accepted: %v", err)
	}
	if _, err := GetRegeneratableHost(id); !errors.Is(err, ErrProgramAlreadyStandalone) {
		t.Fatalf("standalone host accepted as ordinary: %v", err)
	}
	if err := EndStandaloneGrace(id, got.NodeKeyRotationGeneration); err != nil {
		t.Fatal(err)
	}
	if _, key, err := LookupPreviousStandaloneTarget(id, got.NodeKeyRotationGeneration, secret); err == nil || key != nil {
		t.Fatal("old key still usable after early end")
	}
	if err := state.RegenerateProgramWithGrace(t.Context(), secret, next, fp, "linux-amd64", false, func() error { return nil }); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatal("stale state allowed a second conversion")
	}
	standalone, err := GetStandaloneHost(id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, platform := standalone.Endpoint(); platform != "linux-amd64" {
		t.Fatalf("converted node lost platform: %q", platform)
	}
	immediate := Host{Name: "immediate.example", Port: 5922}
	if err := immediate.CreateWithPreparedNodeKey(secret, [32]byte{3}, nil); err != nil {
		t.Fatal(err)
	}
	state, err = GetRegeneratableHost(int(immediate.Id))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.RegenerateProgramWithGrace(t.Context(), secret, [32]byte{4}, strings.Repeat("cd", 32), "linux-arm64", true, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	var converted Host
	if err := converted.Find(int(immediate.Id)); err != nil || converted.StandalonePlatform != "linux-arm64" || converted.GraceUntil != 0 || converted.PreviousNodeKeyCiphertext != "" {
		t.Fatalf("immediate conversion kept previous key: %+v %v", converted, err)
	}
}

func TestRegenerateProgramRejectsUnsupportedHosts(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Host{}) })
	unprovisioned := Host{Name: "no-key.example", Port: 5923}
	if _, err := unprovisioned.Create(); err != nil {
		t.Fatal(err)
	}
	first, err := GetRegeneratableHost(int(unprovisioned.Id))
	if err != nil {
		t.Fatal(err)
	}
	fp := strings.Repeat("ab", 32)
	if err := first.RegenerateProgramWithGrace(t.Context(), nodeKeyTestStorageSecret, [32]byte{8}, fp, "linux-amd64", false, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	var issued Host
	if err := issued.Find(int(unprovisioned.Id)); err != nil || issued.StandalonePlatform == "" || issued.GraceUntil != 0 || !issued.HasNodeKey {
		t.Fatal("first download did not provision identity without grace")
	}
	pending := Host{Name: "pending.example", Port: 5924}
	if err := pending.CreateWithPreparedNodeKey(nodeKeyTestStorageSecret, [32]byte{5}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Exec("UPDATE "+engine.Quote(engine.TableName(&Host{}))+" SET pending_node_key_ciphertext = 'pending' WHERE id = ?", pending.Id); err != nil {
		t.Fatal(err)
	}
	state, err := GetRegeneratableHost(int(pending.Id))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.RegenerateProgramWithGrace(t.Context(), nodeKeyTestStorageSecret, [32]byte{9}, fp, "linux-amd64", false, func() error { t.Fatal("must not build with grace"); return nil }); !errors.Is(err, ErrHostNodeKeyRotationConflict) {
		t.Fatal(err)
	}
	if err := state.RegenerateProgramWithGrace(t.Context(), nodeKeyTestStorageSecret, [32]byte{9}, fp, "linux-amd64", true, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	var replaced Host
	if err := replaced.Find(int(pending.Id)); err != nil || replaced.HasPendingNodeKeyRotation || replaced.GraceUntil != 0 || replaced.StandalonePlatform == "" {
		t.Fatal("pending rotation not atomically retired")
	}
	if _, err := GetRegeneratableHost(0); !errors.Is(err, ErrHostNodeNotFound) {
		t.Fatalf("invalid host id accepted: %v", err)
	}
	if _, err := GetRegeneratableHost(32000); !errors.Is(err, ErrHostNodeNotFound) {
		t.Fatalf("missing host accepted: %v", err)
	}
}

package models

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func TestHostProgramEncryptionBindsMetadata(t *testing.T) {
	payload := []byte("sensitive node program")
	digest := sha256.Sum256(payload)
	program := HostProgram{
		HostId: 7, Generation: 2, Format: "standalone", Platform: "linux-amd64",
		Filename: "gocron-node-7-linux-amd64", Size: int64(len(payload)), Sha256: hex.EncodeToString(digest[:]),
	}
	sealed, err := SealHostProgram(&program, nodeKeyTestStorageSecret, payload)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, payload) {
		t.Fatal("stored node program is not encrypted")
	}
	opened, err := OpenHostProgram(&program, nodeKeyTestStorageSecret, sealed)
	if err != nil || !bytes.Equal(opened, payload) {
		t.Fatalf("cannot decrypt stored program: %v", err)
	}
	for _, change := range []func(*HostProgram){
		func(p *HostProgram) { p.HostId++ },
		func(p *HostProgram) { p.Generation++ },
		func(p *HostProgram) { p.Format = "zip" },
		func(p *HostProgram) { p.Platform = "linux-arm64" },
		func(p *HostProgram) { p.Filename = "other" },
		func(p *HostProgram) { p.Sha256 = strings.Repeat("0", 64) },
	} {
		changed := program
		change(&changed)
		if _, err := OpenHostProgram(&changed, nodeKeyTestStorageSecret, sealed); err == nil {
			t.Fatal("stored program accepted changed metadata")
		}
	}
	if _, err := OpenHostProgram(&program, "different-secret", sealed); err == nil {
		t.Fatal("stored program accepted a different storage secret")
	}
}

func TestHostProgramSchemaAndHistory(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Host{}, &HostProgram{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&HostProgram{}, &Host{}) })
	host := Host{Name: "programs.example"}
	if _, err := host.Create(); err != nil {
		t.Fatal(err)
	}
	for i, generation := range []int64{0, 1} {
		program := HostProgram{HostId: host.Id, Generation: generation, Format: "standalone",
			Platform: "linux-amd64", Filename: "node.bin", Size: 1, Sha256: strings.Repeat("a", 64),
			StorageName: strings.Repeat(string(rune('a'+i)), 32) + ".enc"}
		if _, err := Db.Insert(&program); err != nil {
			t.Fatal(err)
		}
	}
	programs, err := ListHostPrograms(host.Id)
	if err != nil || len(programs) != 2 || programs[0].Generation != 1 || programs[1].Generation != 0 {
		t.Fatalf("unexpected program history: %+v %v", programs, err)
	}
	if _, err := FindHostProgram(programs[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := FindHostProgram(999999); !errors.Is(err, ErrHostProgramNotFound) {
		t.Fatalf("missing program: %v", err)
	}
	if err := new(Migration).EnsureHostProgramSchema(engine); err != nil {
		t.Fatal(err)
	}
}

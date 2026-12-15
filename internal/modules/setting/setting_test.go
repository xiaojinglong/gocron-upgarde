package setting

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteProtectsConfigCredentials(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.ini")
	if err := Write([]string{"db.password", "temporary-test-secret"}, path); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil || got.Db.Password != "temporary-test-secret" {
		t.Fatalf("configuration did not round-trip: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("expected credential file mode 0600, got %04o", info.Mode().Perm())
	}
}

func TestNodeKeyStorageSecretNeverUsesEphemeralFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.ini")
	if err := Write([]string{"db.password", "synthetic"}, path); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil || got.AuthSecret == "" || got.NodeKeyStorageSecret != "" {
		t.Fatal("missing auth_secret must not become a transient storage root")
	}
	if err := Write([]string{"auth_secret", "synthetic-persisted-secret"}, path); err != nil {
		t.Fatal(err)
	}
	got, err = Read(path)
	if err != nil || got.NodeKeyStorageSecret != "synthetic-persisted-secret" {
		t.Fatal("persisted auth_secret was not selected as storage root")
	}
}

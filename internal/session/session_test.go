package session

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSaveLoadDelete(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "cfg")
	t.Setenv(EnvConfigDir, dir)

	if _, err := Load(); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Load before save: %v", err)
	}
	if err := Save(&Session{Token: "tok", Username: "00000000", ClientID: 1}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, "session.json"))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("file mode = %v, want 0600", fi.Mode().Perm())
		}
	}
	s, err := Load()
	if err != nil || s.Token != "tok" || s.ClientID != 1 {
		t.Fatalf("Load = %+v, %v", s, err)
	}
	if err := Delete(); err != nil {
		t.Fatal(err)
	}
	if err := Delete(); err != nil {
		t.Fatalf("second Delete: %v", err)
	}
	if _, err := Load(); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Load after delete: %v", err)
	}
}

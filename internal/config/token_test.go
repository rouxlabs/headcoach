package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTokenFile(t *testing.T) {
	tmp := isolate(t)
	if ReadToken() != "" {
		t.Fatal("a token without a file")
	}
	token, err := NewToken()
	if err != nil || len(token) != 64 {
		t.Fatalf("token %q, %v", token, err)
	}
	path := filepath.Join(tmp, "default-state", "token")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 || TokenPath() != path {
		t.Fatalf("token file %v, %v", info, err)
	}
	// One header line, as curl -H @file reads it.
	if raw, _ := os.ReadFile(path); string(raw) != "Authorization: Bearer "+token+"\n" {
		t.Errorf("file holds %q", raw)
	}
	// Each start takes a new one, in a file only you can read, whatever the mode of the one before.
	os.Chmod(path, 0o644)
	again, err := NewToken()
	if err != nil || again == token || len(again) != 64 || ReadToken() != again {
		t.Errorf("second token %q, %v", again, err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode())
	}
	// A file that holds no token is no token.
	for _, bad := range []string{"", "Bearer x", "Authorization: Bearer a b"} {
		write(t, path, bad)
		if ReadToken() != "" {
			t.Errorf("%q read as a token", bad)
		}
	}
}

func TestATokenWhenTheFileCannotBeWritten(t *testing.T) {
	tmp := isolate(t)
	blocker := filepath.Join(tmp, "a-file")
	write(t, blocker, "")
	t.Setenv("HC_STATE_DIR", filepath.Join(blocker, "state"))
	// The daemon still starts, with a token no file holds: hc on this computer gets in another way.
	if token, err := NewToken(); err == nil || len(token) != 64 {
		t.Errorf("token %q, %v", token, err)
	}
}

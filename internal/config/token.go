package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

// tokenPrefix starts the one line of the token file: a header, as curl -H @file reads it, so that the
// hook scripts send the token without putting it on a command line.
const tokenPrefix = "Authorization: Bearer "

// TokenPath is the file that holds the token the daemon asks of hc, the hooks and the status line.
func TokenPath() string { return filepath.Join(StateDir(), "token") }

// ReadToken returns the token in TokenPath, empty when the file is missing or not a token file.
func ReadToken() string { return ReadTokenFile(TokenPath()) }

// ReadTokenFile returns the token in a token file, empty when it is missing or not a token file.
func ReadTokenFile(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	token, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), tokenPrefix)
	if !ok || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return ""
	}
	return token
}

// NewToken writes a new token in TokenPath and returns it. The daemon takes a new one each time it
// starts: one another account learned while the daemon was down, from a client that sent it to whatever
// listened on the port, is worth nothing once it runs again. Only you can read the file. When the file
// cannot be written, it still returns the new token, with the error.
func NewToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	return token, WriteTokenFile(TokenPath(), token)
}

// WriteTokenFile puts token in a token file at path, readable by you only.
func WriteTokenFile(path, token string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".token-*") // created readable by you only
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.WriteString(tokenPrefix + token + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

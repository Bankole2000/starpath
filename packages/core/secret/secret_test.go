package secret_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Bankole2000/starpath/packages/core/secret"
)

func write(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadFileStripsLineEndings(t *testing.T) {
	for name, content := range map[string]string{"none": "abc123", "lf": "abc123\n", "crlf": "abc123\r\n"} {
		t.Run(name, func(t *testing.T) {
			got, err := secret.ReadFile(write(t, content))
			if err != nil || got != "abc123" {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}

func TestEmptyAndMissing(t *testing.T) {
	if _, err := secret.ReadFile(write(t, "\r\n")); !errors.Is(err, secret.ErrEmpty) {
		t.Errorf("want ErrEmpty, got %v", err)
	}
	if _, err := secret.ReadFile(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Error("want an error for a missing file")
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("STARPATH_TEST_PASSWORD_FILE", "")
	if s, err := secret.FromEnv("STARPATH_TEST_PASSWORD_FILE"); s != "" || err != nil {
		t.Fatalf("unset variable: got %q, %v", s, err)
	}
	t.Setenv("STARPATH_TEST_PASSWORD_FILE", write(t, "pw-from-file\n"))
	if s, err := secret.FromEnv("STARPATH_TEST_PASSWORD_FILE"); s != "pw-from-file" || err != nil {
		t.Fatalf("got %q, %v", s, err)
	}
}

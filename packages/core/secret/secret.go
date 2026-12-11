// Package secret reads secrets from files, the way the deployment bundle provides them
// (infra/compose: Compose secrets at /run/secrets/<name>, named by *_PASSWORD_FILE).
package secret

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// ErrEmpty is returned when a secret file holds nothing but whitespace.
var ErrEmpty = errors.New("secret file is empty")

// ReadFile returns the secret in path without surrounding line breaks, so a file written
// with a trailing "\n" or "\r\n" (e.g. on Windows) gives the same secret.
func ReadFile(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the path is configuration, by design
	if err != nil {
		return "", fmt.Errorf("read secret: %w", err)
	}
	s := strings.Trim(string(data), "\r\n")
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("%s: %w", path, ErrEmpty)
	}
	return s, nil
}

// FromEnv reads the secret whose file path is in the environment variable fileVar
// (e.g. STARPATH_DATABASE_PASSWORD_FILE). It returns "" and no error when the variable is
// unset, for local development with trust authentication.
func FromEnv(fileVar string) (string, error) {
	path := os.Getenv(fileVar)
	if path == "" {
		return "", nil
	}
	s, err := ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s: %w", fileVar, err)
	}
	return s, nil
}

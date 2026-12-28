package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hvish/taskroll/internal/web"
)

// homeEnv moves the directory that holds what is this machine's own.
const homeEnv = "TASKROLL_HOME"

// home is where taskroll keeps what belongs to this machine rather than to a
// repository: the access tokens of the servers it signs in to, and, where a
// server runs, its settings. It is ~/.taskroll unless TASKROLL_HOME says
// otherwise.
func home() (string, error) {
	if dir := os.Getenv(homeEnv); dir != "" {
		return filepath.Abs(dir)
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("%w; set %s", err, homeEnv)
	}
	return filepath.Join(dir, ".taskroll"), nil
}

func homeFile(name string) (string, error) {
	dir, err := home()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

// readHome fills v from a file in home; one that is not there leaves v as it
// is.
func readHome(name string, v any) error {
	path, err := homeFile(name)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// writeHome writes a file in home, readable by this user only.
func writeHome(name string, data []byte) (string, error) {
	path, err := homeFile(name)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return path, web.WriteSecret(path, data)
}

func writeHomeJSON(name string, v any) (string, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	return writeHome(name, append(raw, '\n'))
}

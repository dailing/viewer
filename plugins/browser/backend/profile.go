package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// disablePasswordManagerPrompts keeps Viewer profile logins intact while
// preventing Chrome-native password save and leak-detection UI from taking
// input away from the streamed webpage.
func disablePasswordManagerPrompts(profileDir string) error {
	defaultDir := filepath.Join(profileDir, "Default")
	path := filepath.Join(defaultDir, "Preferences")
	preferences := map[string]any{}
	data, err := os.ReadFile(path)
	if err == nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &preferences); err != nil {
			return fmt.Errorf("decode Chrome preferences: %w", err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	changed := disablePreference(preferences, "credentials_enable_service")
	profile := map[string]any{}
	if raw, exists := preferences["profile"]; exists {
		var ok bool
		profile, ok = raw.(map[string]any)
		if !ok {
			return errors.New("Chrome preferences profile is not an object")
		}
	}
	for _, key := range []string{"password_manager_enabled", "password_manager_leak_detection"} {
		if disablePreference(profile, key) {
			changed = true
		}
	}
	if len(profile) > 0 {
		if _, exists := preferences["profile"]; !exists {
			preferences["profile"] = profile
			changed = true
		}
	}
	if !changed {
		return nil
	}
	data, err = json.MarshalIndent(preferences, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(defaultDir, ".Preferences-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}

func disablePreference(preferences map[string]any, key string) bool {
	if enabled, ok := preferences[key].(bool); ok && !enabled {
		return false
	}
	preferences[key] = false
	return true
}

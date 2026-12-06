package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDisablePasswordManagerPrompts(t *testing.T) {
	profileDir := t.TempDir()
	defaultDir := filepath.Join(profileDir, "Default")
	if err := os.MkdirAll(defaultDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(defaultDir, "Preferences")
	initial := []byte(`{"homepage":"https://example.com","profile":{"name":"Person 1","password_manager_enabled":true,"credentials_enable_autosignin":true}}`)
	if err := os.WriteFile(path, initial, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := disablePasswordManagerPrompts(profileDir); err != nil {
		t.Fatal(err)
	}
	assertPasswordManagerPreferences(t, path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var preferences map[string]any
	if err := json.Unmarshal(data, &preferences); err != nil {
		t.Fatal(err)
	}
	if preferences["homepage"] != "https://example.com" {
		t.Fatalf("unrelated preference was lost: %#v", preferences)
	}
	profile := preferences["profile"].(map[string]any)
	if profile["name"] != "Person 1" || profile["credentials_enable_autosignin"] != true {
		t.Fatalf("unrelated profile preferences were lost: %#v", profile)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := disablePasswordManagerPrompts(profileDir); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Fatal("already-disabled preferences were rewritten")
	}
}

func TestDisablePasswordManagerPromptsCreatesDefaultProfile(t *testing.T) {
	profileDir := t.TempDir()
	if err := disablePasswordManagerPrompts(profileDir); err != nil {
		t.Fatal(err)
	}
	assertPasswordManagerPreferences(t, filepath.Join(profileDir, "Default", "Preferences"))
}

func TestDisablePasswordManagerPromptsRejectsInvalidPreferences(t *testing.T) {
	for name, contents := range map[string]string{
		"invalid JSON":    `{`,
		"invalid profile": `{"profile":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			profileDir := t.TempDir()
			defaultDir := filepath.Join(profileDir, "Default")
			if err := os.MkdirAll(defaultDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(defaultDir, "Preferences"), []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := disablePasswordManagerPrompts(profileDir); err == nil {
				t.Fatal("invalid Chrome preferences unexpectedly succeeded")
			}
		})
	}
}

func assertPasswordManagerPreferences(t *testing.T, path string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var preferences map[string]any
	if err := json.Unmarshal(data, &preferences); err != nil {
		t.Fatal(err)
	}
	if preferences["credentials_enable_service"] != false {
		t.Fatalf("password save service = %#v", preferences["credentials_enable_service"])
	}
	profile, ok := preferences["profile"].(map[string]any)
	if !ok {
		t.Fatalf("profile preferences = %#v", preferences["profile"])
	}
	for _, key := range []string{"password_manager_enabled", "password_manager_leak_detection"} {
		if profile[key] != false {
			t.Fatalf("%s = %#v", key, profile[key])
		}
	}
}

package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func errorf(code, format string, args ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

func randomToken(prefix string, size int) (string, error) {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		return "", errorf("random_failed", "could not create token: %v", err)
	}
	return prefix + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(data), nil
}

func deviceID(serial string) string {
	digest := sha256.Sum256([]byte(serial))
	return "dv_" + base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(digest[:16])
}

func stringField(value map[string]any, key string) string {
	text, _ := value[key].(string)
	return text
}

func intField(value map[string]any, key string) int {
	number, _ := numberValue(value[key])
	return int(number)
}

func numberValue(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int64:
		return float64(number), true
	case json.Number:
		parsed, err := number.Float64()
		return parsed, err == nil
	case string:
		parsed, err := strconv.ParseFloat(number, 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func atomicSave(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func defaultDataPath(parts ...string) string {
	var root string
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		root = filepath.Join(dir, "viewer")
	} else if home, err := os.UserHomeDir(); err == nil {
		root = filepath.Join(home, ".local", "share", "viewer")
	} else {
		root = "."
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

func cleanText(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	if len(value) > limit {
		return value[:limit]
	}
	return value
}

func leaseExpired(lease *Lease, now time.Time) bool {
	return lease == nil || !lease.ExpiresAt.After(now)
}

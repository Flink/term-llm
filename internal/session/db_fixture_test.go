package session

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

var emptySessionDBFixture struct {
	sync.Once
	data []byte
	err  error
}

// seedSessionTestDB copies an immutable, empty current-schema fixture. Tests
// still use independent file databases (including WAL/read pools and reopen),
// but transcript tests need not repeat every historical migration. Migration
// and fresh-database tests deliberately continue constructing their own schema.
func seedSessionTestDB(t *testing.T, path string) string {
	t.Helper()
	emptySessionDBFixture.Do(func() {
		var dir string
		dir, emptySessionDBFixture.err = os.MkdirTemp("", "term-llm-session-template-*")
		if emptySessionDBFixture.err != nil {
			return
		}
		defer os.RemoveAll(dir)
		source := filepath.Join(dir, "sessions.db")
		store, err := NewSQLiteStore(Config{Enabled: true, Path: source})
		if err != nil {
			emptySessionDBFixture.err = err
			return
		}
		if emptySessionDBFixture.err = store.Close(); emptySessionDBFixture.err != nil {
			return
		}
		emptySessionDBFixture.data, emptySessionDBFixture.err = os.ReadFile(source)
	})
	if emptySessionDBFixture.err != nil {
		t.Fatalf("create empty session fixture: %v", emptySessionDBFixture.err)
	}
	if err := os.WriteFile(path, emptySessionDBFixture.data, 0o600); err != nil {
		t.Fatalf("seed session database: %v", err)
	}
	return path
}

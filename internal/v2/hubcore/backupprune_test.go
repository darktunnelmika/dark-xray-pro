package hubcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The daily backup also tidies the copies installs leave behind: the ten
// newest stay, older ones go with their -wal/-shm leftovers, and nothing
// else in the folder is touched.
func TestAutoBackupPrunesPreInstallCopies(t *testing.T) {
	s, _ := newStore(t)
	dir := t.TempDir()
	base := time.Now().Add(-48 * time.Hour)
	touch := func(name string, age int) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		at := base.Add(-time.Duration(age) * time.Hour)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 14; i++ { // 0 is the newest
		touch(fmt.Sprintf("pre-v2.1.%d-2026.sqlite", 100-i), i)
	}
	touch("pre-v2.1.100-2026.sqlite-wal", 0) // of a copy that stays
	touch("pre-v2.1.87-2026.sqlite-shm", 13) // of a copy that goes
	touch("pre-v2.0.1-2025.sqlite-wal", 99)  // its copy is long gone
	touch("notes.txt", 500)
	touch("pre-vacation.txt", 500)
	if _, err := s.AutoBackup(context.Background(), dir, 14); err != nil {
		t.Fatal(err)
	}
	left := map[string]bool{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		left[e.Name()] = true
	}
	for i := 0; i < 14; i++ {
		name := fmt.Sprintf("pre-v2.1.%d-2026.sqlite", 100-i)
		if left[name] != (i < preInstallKeep) {
			t.Fatalf("%s: kept=%v", name, left[name])
		}
	}
	if !left["pre-v2.1.100-2026.sqlite-wal"] || left["pre-v2.1.87-2026.sqlite-shm"] || left["pre-v2.0.1-2025.sqlite-wal"] {
		t.Fatalf("leftovers: %v", left)
	}
	if !left["notes.txt"] || !left["pre-vacation.txt"] {
		t.Fatal("other files are not touched")
	}
	daily := 0
	for n := range left {
		if len(n) > 8 && n[:8] == "dark-v2-" {
			daily++
		}
	}
	if daily != 1 {
		t.Fatalf("daily backups: %d", daily)
	}
}

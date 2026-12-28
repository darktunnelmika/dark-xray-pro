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

// Snapshots: the newest of each day stays for the newest days, and the
// newest three whatever their day, so a day of many installs does not push
// a week out.
func TestBackupsToDrop(t *testing.T) {
	names := []string{
		"dark-v2-20261224-174347.sqlite.gz",
		"dark-v2-20261225-174404.sqlite.gz", "dark-v2-20261225-221749.sqlite.gz", "dark-v2-20261225-231246.sqlite.gz",
		"dark-v2-20261226-000307.sqlite.gz", "dark-v2-20261226-231656.sqlite.gz",
		"dark-v2-20261227-231720.sqlite.gz",
		"dark-v2-20261228-160639.sqlite.gz", "dark-v2-20261228-163954.sqlite.gz", "dark-v2-20261228-174403.sqlite.gz", "dark-v2-20261228-214740.sqlite.gz", "dark-v2-20261228-222344.sqlite.gz",
	}
	gone := map[string]bool{}
	for _, n := range backupsToDrop(names, 14) {
		gone[n] = true
	}
	want := map[string]bool{ // what goes: every day's earlier ones, but for the newest three
		"dark-v2-20261225-174404.sqlite.gz": true, "dark-v2-20261225-221749.sqlite.gz": true,
		"dark-v2-20261226-000307.sqlite.gz": true,
		"dark-v2-20261228-160639.sqlite.gz": true, "dark-v2-20261228-163954.sqlite.gz": true,
	}
	if len(gone) != len(want) {
		t.Fatalf("dropped %v", gone)
	}
	for n := range want {
		if !gone[n] {
			t.Fatalf("%s should go: %v", n, gone)
		}
	}
	// Only the newest two days: the three newest and one more day's newest.
	gone = map[string]bool{}
	for _, n := range backupsToDrop(names, 2) {
		gone[n] = true
	}
	for _, n := range []string{"dark-v2-20261228-222344.sqlite.gz", "dark-v2-20261228-214740.sqlite.gz", "dark-v2-20261228-174403.sqlite.gz", "dark-v2-20261227-231720.sqlite.gz"} {
		if gone[n] {
			t.Fatalf("%s should stay: %v", n, gone)
		}
	}
	if len(gone) != len(names)-4 {
		t.Fatalf("two days kept: dropped %d of %d", len(gone), len(names))
	}
	if len(backupsToDrop(names, 0)) != 0 || len(backupsToDrop(nil, 14)) != 0 {
		t.Fatal("keep 0 keeps everything; nothing to drop from nothing")
	}
}

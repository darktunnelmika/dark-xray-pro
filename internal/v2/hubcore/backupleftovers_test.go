package hubcore

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Opening the store removes what cut-off backups left behind, but only
// what is an hour old: a backup being written is left alone.
func TestBackupLeftovers(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "v2.sqlite")
	old := time.Now().Add(-2 * time.Hour)
	mk := func(p string, age time.Time) string {
		p = filepath.Join(dir, p)
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, age, age)
		return p
	}
	gone := []string{mk("snapshot-1.sqlite", old), mk("snapshot-2.sqlite-journal", old), mk("backups/x.sqlite.gz.partial", old), mk("backups/snapshot-3.sqlite", old)}
	kept := []string{mk("snapshot-new.sqlite", time.Now()), mk("backups/dark-v2-20260101-000000.sqlite.gz", old), mk("other.txt", old)}
	drill := filepath.Join(dir, "drill-1")
	_ = os.Mkdir(drill, 0o700)
	_ = os.Chtimes(drill, old, old)
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, p := range gone {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s should be gone", p)
		}
	}
	for _, p := range kept {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s should stay", p)
		}
	}
	if _, err := os.Stat(drill); err == nil {
		t.Fatal("old drill folder should be gone")
	}
}

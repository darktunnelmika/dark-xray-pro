package hubcore

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Backups are a consistent SQLite snapshot (VACUUM INTO) of the whole v2
// store: nodes, inbounds with keys, clients, resellers, credit ledger and
// usage. A snapshot is small because usage is kept as totals, not events.

// SnapshotTo writes a consistent copy of the store to path.
func (s *Store) SnapshotTo(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%w: %s exists", ErrInvalid, path)
	}
	_, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// WriteBackup streams a gzip-compressed snapshot to w.
func (s *Store) WriteBackup(ctx context.Context, tmpDir string, w io.Writer) error {
	f, err := os.CreateTemp(tmpDir, "snapshot-*.sqlite")
	if err != nil {
		return err
	}
	name := f.Name()
	f.Close()
	os.Remove(name) // VACUUM INTO needs a path that does not exist yet
	defer os.Remove(name)
	if err := s.SnapshotTo(ctx, name); err != nil {
		return err
	}
	src, err := os.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	gz := gzip.NewWriter(w)
	if _, err := io.Copy(gz, src); err != nil {
		return err
	}
	return gz.Close()
}

// AutoBackup writes dir/dark-v2-<time>.sqlite.gz and keeps the newest of
// each of the last keep days that have one, and the newest three whatever
// their day. It runs once a day and at every start of the hub, and a day of
// several installs used to push a week of days out of "the newest keep":
// on 28 Dec 2026 the 14 copies on the hub reached back five days.
func (s *Store) AutoBackup(ctx context.Context, dir string, keep int) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "dark-v2-"+s.now().UTC().Format("20060102-150405")+".sqlite.gz")
	tmp := path + ".partial"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	err = s.WriteBackup(ctx, dir, f)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	entries, _ := os.ReadDir(dir)
	var names []string
	for _, e := range entries {
		// Leftovers of a backup that was cut off (a restart mid-way).
		if strings.HasPrefix(e.Name(), "snapshot-") || strings.HasSuffix(e.Name(), ".partial") {
			if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > time.Hour { // real file times, not the store clock
				os.Remove(filepath.Join(dir, e.Name()))
			}
			continue
		}
		if strings.HasPrefix(e.Name(), "dark-v2-") && strings.HasSuffix(e.Name(), ".sqlite.gz") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, n := range backupsToDrop(names, keep) {
		os.Remove(filepath.Join(dir, n))
	}
	prunePreInstall(dir, entries, preInstallKeep)
	return path, nil
}

// backupsToDrop picks, from the snapshots' names in order of time, the ones
// that go: all but the newest three and the newest of each of the newest
// keep days. keep 0 keeps everything.
func backupsToDrop(names []string, keep int) []string {
	if keep <= 0 {
		return nil
	}
	day := func(n string) string { // dark-v2-20261228-163954.sqlite.gz
		n = strings.TrimPrefix(n, "dark-v2-")
		if len(n) >= 8 {
			return n[:8]
		}
		return n
	}
	var drop []string
	days, kept := map[string]bool{}, 0
	for i := len(names) - 1; i >= 0; i-- {
		d := day(names[i])
		if kept >= 3 && (days[d] || len(days) >= keep) {
			drop = append(drop, names[i])
			continue
		}
		days[d] = true
		kept++
	}
	return drop
}

// preInstallKeep is how many of the copies an install makes of the database
// (pre-v<version>-<time>.sqlite, as large as the database itself) stay. Each
// has a snapshot of the same minute beside it (the hub makes one as it
// starts), so these are only for undoing the last installs by hand.
const preInstallKeep = 4

// prunePreInstall removes the oldest pre-install copies beyond keep, and
// the -wal/-shm leftovers of copies that are gone. Nothing removed them
// before: 39 of them had taken 10 GB of the hub's disk by 27 Dec 2026.
func prunePreInstall(dir string, entries []os.DirEntry, keep int) {
	type copyFile struct {
		name string
		at   time.Time
	}
	var copies []copyFile
	have := map[string]bool{}
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, "pre-v") || !strings.HasSuffix(n, ".sqlite") {
			continue
		}
		if fi, err := e.Info(); err == nil {
			copies = append(copies, copyFile{n, fi.ModTime()})
			have[n] = true
		}
	}
	sort.Slice(copies, func(i, j int) bool { return copies[i].at.After(copies[j].at) }) // newest first
	for i := keep; i < len(copies) && keep > 0; i++ {
		os.Remove(filepath.Join(dir, copies[i].name))
		delete(have, copies[i].name)
	}
	for _, e := range entries {
		n := e.Name()
		for _, tail := range []string{"-wal", "-shm"} {
			if strings.HasPrefix(n, "pre-v") && strings.HasSuffix(n, ".sqlite"+tail) && !have[strings.TrimSuffix(n, tail)] {
				os.Remove(filepath.Join(dir, n))
			}
		}
	}
}

// RestoreBackup replaces dbPath with a gzip snapshot. The HUB must be
// stopped; the previous database is kept next to it with a timestamp.
func RestoreBackup(backupPath, dbPath string) error {
	in, err := os.Open(backupPath)
	if err != nil {
		return err
	}
	defer in.Close()
	gz, _, err := backupParts(in)
	if err != nil {
		return fmt.Errorf("not a dark-v2 backup: %w", err)
	}
	tmp := dbPath + ".restore"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, gz); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	out.Close()
	// Validate it opens as a v2 store before swapping it in.
	st, err := Open(tmp)
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("backup does not open: %w", err)
	}
	if _, err := st.Nodes(context.Background()); err != nil {
		st.Close()
		os.Remove(tmp)
		return fmt.Errorf("backup is not a dark-v2 store: %w", err)
	}
	st.Close()
	if _, err := os.Stat(dbPath); err == nil {
		old := dbPath + ".before-restore-" + time.Now().UTC().Format("20060102-150405")
		if err := os.Rename(dbPath, old); err != nil {
			return err
		}
		os.Remove(dbPath + "-wal")
		os.Remove(dbPath + "-shm")
	}
	os.Remove(tmp + "-wal")
	os.Remove(tmp + "-shm")
	return os.Rename(tmp, dbPath)
}

// removeBackupLeftovers deletes what backups that were cut off left behind
// (the HUB stopped or killed mid-way): snapshots next to the database and in
// backups/, half-written .partial files and backup-drill folders. Only those
// untouched for an hour: a command run next to the HUB must not take away a
// backup the HUB is writing.
func (s *Store) removeBackupLeftovers() {
	cut := time.Now().Add(-time.Hour)
	for _, dir := range []string{s.tmpDir(), filepath.Join(s.tmpDir(), "backups")} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			n := e.Name()
			old := false
			if fi, err := e.Info(); err == nil {
				old = fi.ModTime().Before(cut)
			}
			if !old {
				continue
			}
			switch {
			case !e.IsDir() && strings.HasPrefix(n, "snapshot-") && strings.Contains(n, ".sqlite"),
				!e.IsDir() && strings.HasSuffix(n, ".partial"):
				os.Remove(filepath.Join(dir, n))
			case e.IsDir() && strings.HasPrefix(n, "drill-") && dir == s.tmpDir():
				os.RemoveAll(filepath.Join(dir, n))
			}
		}
	}
}

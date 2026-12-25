package nodeagent

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The guard in the agent is the repo's ops/backpack-guard, byte for byte.
func TestBPGuardMatchesOps(t *testing.T) {
	for _, f := range bpGuardTargets {
		ops, err := os.ReadFile(filepath.Join("..", "..", "..", "ops", "backpack-guard", f.name))
		if err != nil {
			t.Fatal(err)
		}
		emb, _ := bpGuardFiles.ReadFile("bpguard/" + f.name)
		if !bytes.Equal(ops, emb) {
			t.Fatalf("%s: nodeagent/bpguard differs from ops/backpack-guard (copy it again)", f.name)
		}
	}
}

func TestBPGuardEnsure(t *testing.T) {
	root := t.TempDir()
	var cmds []string
	g := BPGuard{Root: root, Run: func(name string, args ...string) error {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		return nil
	}}
	write := func(p, s string) {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		if err := os.WriteFile(filepath.Join(root, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// No BackPack tunnel: nothing to do.
	if ch, err := g.Ensure(); ch || err != nil || len(cmds) != 0 {
		t.Fatal("no tunnels", ch, err, cmds)
	}
	write("/etc/systemd/system/backpack-server-2443-kharej.service", "x")
	write("/etc/systemd/system/claude-bp-guard.timer", "old")
	write("/usr/local/sbin/claude-bp-guard", "old")
	write("/etc/default/claude-bp-guard", "LIMIT_MB=493")
	ch, err := g.Ensure()
	if !ch || err != nil {
		t.Fatal(ch, err)
	}
	for _, f := range bpGuardTargets {
		st, err := os.Stat(filepath.Join(root, f.path))
		if err != nil || st.Mode().Perm() != f.mode {
			t.Fatalf("%s: %v %v", f.path, err, st)
		}
	}
	for _, gone := range []string{"/etc/systemd/system/claude-bp-guard.timer", "/usr/local/sbin/claude-bp-guard", "/etc/default/claude-bp-guard"} {
		if _, err := os.Stat(filepath.Join(root, gone)); err == nil {
			t.Fatal("still there:", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "/etc/default/claude-bp-guard.old")); err != nil {
		t.Fatal("old settings kept aside", err)
	}
	if got := strings.Join(cmds, "|"); got != "systemctl disable --now claude-bp-guard.timer|systemctl daemon-reload|systemctl enable --now dark-bp-guard.timer dark-bp-daily.timer" {
		t.Fatal(got)
	}
	// Up to date: nothing changes, nothing runs.
	cmds = nil
	if ch, err := g.Ensure(); ch || err != nil || len(cmds) != 0 {
		t.Fatal("second run", ch, err, cmds)
	}
	// A changed script is put back.
	write("/usr/local/sbin/dark-bp-guard", "edited")
	if ch, _ := g.Ensure(); !ch {
		t.Fatal("restores the script")
	}
	t.Setenv("DXP_BPGUARD", "off")
	write("/usr/local/sbin/dark-bp-guard", "edited")
	if ch, _ := g.Ensure(); ch {
		t.Fatal("DXP_BPGUARD=off")
	}
}

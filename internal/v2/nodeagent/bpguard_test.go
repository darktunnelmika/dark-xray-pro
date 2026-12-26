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
	for _, f := range append(bpGuardTargets, struct {
		name, path string
		mode       os.FileMode
	}{name: "install.sh"}) {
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
	root, state := t.TempDir(), t.TempDir()
	var cmds []string
	g := BPGuard{Root: root, StateDir: state, Run: func(name string, args ...string) error {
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
	ch, err := g.Ensure()
	if !ch || err != nil || len(cmds) != 1 {
		t.Fatal(ch, err, cmds)
	}
	// The install runs as a transient systemd job from the state folder,
	// with every file it needs next to it (no download).
	if !strings.HasPrefix(cmds[0], "systemd-run --unit=dark-bp-guard-install-") || !strings.HasSuffix(cmds[0], "--collect --wait --quiet /bin/bash "+filepath.Join(state, "bpguard", "install.sh")) {
		t.Fatal(cmds[0])
	}
	for _, n := range []string{"install.sh", "dark-bp-guard", "dark-bp-guard.service", "dark-bp-guard.timer", "dark-bp-daily.service", "dark-bp-daily.timer"} {
		b, err := os.ReadFile(filepath.Join(state, "bpguard", n))
		want, _ := bpGuardFiles.ReadFile("bpguard/" + n)
		if err != nil || !bytes.Equal(b, want) {
			t.Fatal(n, err)
		}
	}
	// Installed and identical: nothing runs.
	for _, f := range bpGuardTargets {
		b, _ := bpGuardFiles.ReadFile("bpguard/" + f.name)
		write(f.path, string(b))
	}
	cmds = nil
	if ch, err := g.Ensure(); ch || err != nil || len(cmds) != 0 {
		t.Fatal("up to date", ch, err, cmds)
	}
	// The old guard still there, or an edited script: install again.
	write("/etc/systemd/system/claude-bp-guard.timer", "old")
	if ch, _ := g.Ensure(); !ch {
		t.Fatal("old guard present")
	}
	_ = os.Remove(filepath.Join(root, "/etc/systemd/system/claude-bp-guard.timer"))
	write("/usr/local/sbin/dark-bp-guard", "edited")
	if ch, _ := g.Ensure(); !ch {
		t.Fatal("edited script")
	}
	t.Setenv("DXP_BPGUARD", "off")
	if ch, _ := g.Ensure(); ch {
		t.Fatal("DXP_BPGUARD=off")
	}
}

package nodeagent

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// The BackPack tunnel guard (ops/backpack-guard in the repo; bpguard/ holds
// the same files, checked by a test) ships inside the agent, so every node
// with BackPack tunnels keeps the repo's guard without anyone installing it:
// on start the agent installs it, updates it when it differs, and replaces
// the older claude-bp-guard. Nothing else is run: no command from the HUB.
//
//go:embed bpguard/*
var bpGuardFiles embed.FS

// bpGuardTargets: embedded file -> installed path and mode.
var bpGuardTargets = []struct {
	name, path string
	mode       os.FileMode
}{
	{"dark-bp-guard", "/usr/local/sbin/dark-bp-guard", 0o755},
	{"dark-bp-guard.service", "/etc/systemd/system/dark-bp-guard.service", 0o644},
	{"dark-bp-guard.timer", "/etc/systemd/system/dark-bp-guard.timer", 0o644},
	{"dark-bp-daily.service", "/etc/systemd/system/dark-bp-daily.service", 0o644},
	{"dark-bp-daily.timer", "/etc/systemd/system/dark-bp-daily.timer", 0o644},
}

var bpGuardOld = []string{"claude-bp-guard.timer", "claude-bp-daily.timer", "claude-bp-guard.service", "claude-bp-daily.service"}

// BPGuard installs the guard. Root is "" on a real node (tests use a temp
// folder); Run runs systemctl (nil: the real one).
type BPGuard struct {
	Root string
	Run  func(name string, args ...string) error
	Logf func(string, ...any)
}

func (g BPGuard) p(path string) string { return filepath.Join(g.Root, path) }

func (g BPGuard) run(name string, args ...string) error {
	if g.Run != nil {
		return g.Run(name, args...)
	}
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v: %v: %s", name, args, err, bytes.TrimSpace(out))
	}
	return nil
}

// Ensure installs or updates the guard on a systemd server that has BackPack
// tunnels, and removes claude-bp-guard. It reports whether it changed
// anything. Off with DXP_BPGUARD=off.
func (g BPGuard) Ensure() (bool, error) {
	if os.Getenv("DXP_BPGUARD") == "off" {
		return false, nil
	}
	if g.Root == "" {
		if _, err := os.Stat("/run/systemd/system"); err != nil {
			return false, nil // not systemd
		}
	}
	tunnels, _ := filepath.Glob(g.p("/etc/systemd/system/backpack-server-*.service"))
	if len(tunnels) == 0 {
		return false, nil
	}
	changed := false
	for _, u := range bpGuardOld {
		if _, err := os.Stat(g.p("/etc/systemd/system/" + u)); err == nil {
			_ = g.run("systemctl", "disable", "--now", u)
			if err := os.Remove(g.p("/etc/systemd/system/" + u)); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	_ = os.Remove(g.p("/usr/local/sbin/claude-bp-guard"))
	// Its fixed limit caused the needless restarts: not carried over.
	if _, err := os.Stat(g.p("/etc/default/claude-bp-guard")); err == nil {
		_ = os.Rename(g.p("/etc/default/claude-bp-guard"), g.p("/etc/default/claude-bp-guard.old"))
	}
	for _, t := range bpGuardTargets {
		want, err := bpGuardFiles.ReadFile("bpguard/" + t.name)
		if err != nil {
			return changed, err
		}
		if have, err := os.ReadFile(g.p(t.path)); err == nil && bytes.Equal(have, want) {
			continue
		}
		if err := writeModeFile(g.p(t.path), want, t.mode); err != nil {
			return changed, err
		}
		changed = true
	}
	if !changed {
		return false, nil
	}
	if err := g.run("systemctl", "daemon-reload"); err != nil {
		return true, err
	}
	if err := g.run("systemctl", "enable", "--now", "dark-bp-guard.timer", "dark-bp-daily.timer"); err != nil {
		return true, err
	}
	if g.Logf != nil {
		g.Logf("backpack guard installed or updated (dark-bp-guard, %d tunnels)", len(tunnels))
	}
	return true, nil
}

func writeModeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

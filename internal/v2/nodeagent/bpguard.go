package nodeagent

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// The BackPack tunnel guard (ops/backpack-guard in the repo; bpguard/ holds
// the same files, checked by a test) ships inside the agent, so every node
// with BackPack tunnels keeps the repo's guard without anyone installing it:
// on start the agent installs it (through the repo's install.sh), updates it
// when it differs, and replaces the older claude-bp-guard. Nothing else is
// run: no command comes from the HUB.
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

// BPGuard installs the guard. dark-node runs sandboxed (ProtectSystem=strict:
// only its state folder is writable), so it does not write system files
// itself: it puts the embedded files and install.sh in StateDir/bpguard and
// runs that install.sh as a short transient systemd job. Root is "" on a
// real node (tests use a temp folder); Run runs a command (nil: the real one).
type BPGuard struct {
	Root     string
	StateDir string
	Run      func(name string, args ...string) error
	Logf     func(string, ...any)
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
// tunnels when it is missing, differs from the embedded copy, or the older
// claude-bp-guard is still there. It reports whether it ran the install.
// Off with DXP_BPGUARD=off.
func (g BPGuard) Ensure() (bool, error) {
	if os.Getenv("DXP_BPGUARD") == "off" || g.StateDir == "" {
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
	need := false
	for _, u := range bpGuardOld {
		if _, err := os.Stat(g.p("/etc/systemd/system/" + u)); err == nil {
			need = true
		}
	}
	for _, t := range bpGuardTargets {
		want, err := bpGuardFiles.ReadFile("bpguard/" + t.name)
		if err != nil {
			return false, err
		}
		if have, err := os.ReadFile(g.p(t.path)); err != nil || !bytes.Equal(have, want) {
			need = true
		}
	}
	if !need {
		return false, nil
	}
	dir := filepath.Join(g.StateDir, "bpguard")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	names := []string{"install.sh"}
	for _, t := range bpGuardTargets {
		names = append(names, t.name)
	}
	for _, n := range names {
		b, err := bpGuardFiles.ReadFile("bpguard/" + n)
		if err != nil {
			return false, err
		}
		if err := writeModeFile(filepath.Join(dir, n), b, 0o700); err != nil {
			return false, err
		}
	}
	unit := fmt.Sprintf("dark-bp-guard-install-%d", time.Now().Unix())
	if err := g.run("systemd-run", "--unit="+unit, "--collect", "--wait", "--quiet", "/bin/bash", filepath.Join(dir, "install.sh")); err != nil {
		return true, err
	}
	if g.Logf != nil {
		g.Logf("backpack guard installed or updated (dark-bp-guard, %d tunnels)", len(tunnels))
	}
	return true, nil
}

func writeModeFile(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// setupUninstallEnv points HOME at a temp dir, creates the requested klarity
// files there plus a fake binary, and stubs every seam so tests never touch
// the real binary or need a TTY. Returns the home dir and fake binary path.
func setupUninstallEnv(t *testing.T, files ...string) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on Windows

	for _, f := range files {
		if err := os.WriteFile(filepath.Join(home, f), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(home, "bin", "klarity")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	origLook, origCand, origTTY, origConfirm, origYes :=
		uninstallLookPath, uninstallBinaryCandidates, uninstallStdinIsTerminal, uninstallConfirm, flagUninstallYes
	t.Cleanup(func() {
		uninstallLookPath, uninstallBinaryCandidates, uninstallStdinIsTerminal, uninstallConfirm, flagUninstallYes =
			origLook, origCand, origTTY, origConfirm, origYes
	})
	uninstallLookPath = func(string) (string, error) { return bin, nil }
	uninstallBinaryCandidates = func(string) []string { return nil }
	uninstallStdinIsTerminal = func() bool { return true }
	uninstallConfirm = func(int) (bool, error) {
		t.Fatal("confirm prompt called unexpectedly")
		return false, nil
	}
	flagUninstallYes = false
	return home, bin
}

func runUninstallForTest(t *testing.T) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	c := &cobra.Command{}
	c.SetOut(&out)
	c.SetErr(&errOut)
	err := runUninstall(c, nil)
	return out.String(), errOut.String(), err
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestUninstall_DeclineRemovesNothing(t *testing.T) {
	home, bin := setupUninstallEnv(t, ".klarityconfig.yaml", ".klarity_cache", ".klarity.log")
	asked := 0
	uninstallConfirm = func(n int) (bool, error) {
		asked++
		if n != 4 {
			t.Errorf("confirm got n=%d, want 4", n)
		}
		return false, nil
	}

	out, _, err := runUninstallForTest(t)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if asked != 1 {
		t.Fatalf("confirm called %d times, want 1", asked)
	}
	if !strings.Contains(out, "cancelled") {
		t.Errorf("output missing cancel message:\n%s", out)
	}
	for _, p := range []string{".klarityconfig.yaml", ".klarity_cache", ".klarity.log"} {
		if !exists(filepath.Join(home, p)) {
			t.Errorf("%s was removed despite decline", p)
		}
	}
	if !exists(bin) {
		t.Error("binary removed despite decline")
	}
}

func TestUninstall_ConfirmRemovesAll(t *testing.T) {
	home, bin := setupUninstallEnv(t, ".klarityconfig.yaml", ".klarity_cache", ".klarity.log")
	uninstallConfirm = func(int) (bool, error) { return true, nil }

	out, _, err := runUninstallForTest(t)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, p := range []string{".klarityconfig.yaml", ".klarity_cache", ".klarity.log"} {
		if exists(filepath.Join(home, p)) {
			t.Errorf("%s still exists", p)
		}
	}
	if exists(bin) {
		t.Error("binary still exists")
	}
	if !strings.Contains(out, "4 items removed") {
		t.Errorf("expected '4 items removed' in output:\n%s", out)
	}
}

func TestUninstall_ListsTargetsBeforePrompt(t *testing.T) {
	home, _ := setupUninstallEnv(t, ".klarityconfig.yaml")
	var outAtPrompt string
	var out bytes.Buffer
	uninstallConfirm = func(int) (bool, error) {
		outAtPrompt = out.String()
		return false, nil
	}
	c := &cobra.Command{}
	c.SetOut(&out)
	c.SetErr(&bytes.Buffer{})
	if err := runUninstall(c, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(outAtPrompt, filepath.Join(home, ".klarityconfig.yaml")) {
		t.Errorf("config path not listed before prompt:\n%s", outAtPrompt)
	}
	if strings.Contains(outAtPrompt, ".klarity_cache") {
		t.Errorf("non-existent cache file listed:\n%s", outAtPrompt)
	}
}

func TestUninstall_YesFlagSkipsPrompt(t *testing.T) {
	home, _ := setupUninstallEnv(t, ".klarityconfig.yaml")
	flagUninstallYes = true
	uninstallStdinIsTerminal = func() bool { return false } // works without TTY

	if _, _, err := runUninstallForTest(t); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if exists(filepath.Join(home, ".klarityconfig.yaml")) {
		t.Error("config not removed with --yes")
	}
}

func TestUninstall_NoTTYWithoutYesRefuses(t *testing.T) {
	home, bin := setupUninstallEnv(t, ".klarityconfig.yaml")
	uninstallStdinIsTerminal = func() bool { return false }

	_, _, err := runUninstallForTest(t)
	if !errors.Is(err, errUninstallNeedsYes) {
		t.Fatalf("err = %v, want errUninstallNeedsYes", err)
	}
	if !exists(filepath.Join(home, ".klarityconfig.yaml")) || !exists(bin) {
		t.Error("files removed without confirmation")
	}
}

func TestUninstall_PromptErrorAborts(t *testing.T) {
	home, _ := setupUninstallEnv(t, ".klarityconfig.yaml")
	uninstallConfirm = func(int) (bool, error) { return false, errors.New("user aborted") }

	_, _, err := runUninstallForTest(t)
	if err == nil || !strings.Contains(err.Error(), "prompt error") {
		t.Fatalf("err = %v, want prompt error", err)
	}
	if !exists(filepath.Join(home, ".klarityconfig.yaml")) {
		t.Error("config removed after prompt error")
	}
}

func TestUninstall_NothingToRemove(t *testing.T) {
	setupUninstallEnv(t)
	uninstallLookPath = func(string) (string, error) { return "", errors.New("not found") }

	out, _, err := runUninstallForTest(t)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(out, "Nothing to remove") {
		t.Errorf("expected 'Nothing to remove':\n%s", out)
	}
}

func TestUninstall_BinaryFallbackCandidate(t *testing.T) {
	home, _ := setupUninstallEnv(t)
	uninstallLookPath = func(string) (string, error) { return "", errors.New("not found") }
	cand := filepath.Join(home, "fallback-klarity")
	if err := os.WriteFile(cand, []byte("b"), 0o755); err != nil {
		t.Fatal(err)
	}
	uninstallBinaryCandidates = func(string) []string {
		return []string{filepath.Join(home, "missing"), cand}
	}

	targets, _ := planUninstall(home)
	if len(targets) != 1 || targets[0].Path != cand || !targets[0].Binary {
		t.Fatalf("targets = %+v, want only fallback binary %s", targets, cand)
	}
}

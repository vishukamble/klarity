package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"
	"github.com/vishukamble/klarity/pkg/cache"
	"golang.org/x/term"
)

var flagUninstallYes bool

var uninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Remove klarity binary and config",
	Long: `Removes the klarity binary from PATH and deletes ~/.klarityconfig.yaml.
Also clears the scan cache (~/.klarity_cache) and scan log (~/.klarity.log).

Lists everything that will be deleted and asks for confirmation first.
Use --yes to skip the prompt (required when stdin is not a terminal).`,
	RunE: runUninstall,
}

func init() {
	uninstallCmd.Flags().BoolVarP(&flagUninstallYes, "yes", "y", false, "skip the confirmation prompt")
	rootCmd.AddCommand(uninstallCmd)
}

// uninstallTarget is one file that uninstall will delete.
type uninstallTarget struct {
	Label  string // "config", "cache", "log", "binary"
	Path   string
	Binary bool // binary removal failures get a sudo hint
}

// Injectable seams so tests never touch the real binary or need a TTY.
var (
	uninstallLookPath         = exec.LookPath
	uninstallBinaryCandidates = func(homeDir string) []string {
		return []string{
			filepath.Join(homeDir, "go", "bin", "klarity"),
			filepath.Join(homeDir, ".local", "bin", "klarity"),
			"/usr/local/bin/klarity",
		}
	}
	uninstallStdinIsTerminal = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	uninstallConfirm         = confirmUninstallPrompt
)

// errUninstallNeedsYes is returned when no TTY is available and --yes is absent.
var errUninstallNeedsYes = errors.New("refusing to uninstall without confirmation: stdin is not a terminal (re-run with --yes)")

func runUninstall(cmd *cobra.Command, args []string) error {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolving home dir: %w", err)
	}

	targets, warnings := planUninstall(homeDir)
	for _, w := range warnings {
		fmt.Fprintln(errOut, w)
	}
	if len(targets) == 0 {
		fmt.Fprintln(out, "Nothing to remove — klarity config, cache, log and binary were not found.")
		return nil
	}

	fmt.Fprintln(out, "The following files will be permanently deleted:")
	for _, t := range targets {
		fmt.Fprintf(out, "  • %-7s %s\n", t.Label+":", t.Path)
	}
	fmt.Fprintln(out)

	if !flagUninstallYes {
		if !uninstallStdinIsTerminal() {
			return errUninstallNeedsYes
		}
		ok, err := uninstallConfirm(len(targets))
		if err != nil {
			return fmt.Errorf("prompt error: %w", err)
		}
		if !ok {
			fmt.Fprintln(out, "Uninstall cancelled. Nothing was removed.")
			return nil
		}
	}

	return executeUninstall(out, errOut, targets)
}

// planUninstall returns the files that exist and would be removed, plus any
// non-fatal warnings from resolving paths. It deletes nothing.
func planUninstall(homeDir string) ([]uninstallTarget, []string) {
	var targets []uninstallTarget
	var warnings []string

	addIfExists := func(label, path string, binary bool) {
		if _, err := os.Stat(path); err == nil {
			targets = append(targets, uninstallTarget{Label: label, Path: path, Binary: binary})
		}
	}

	addIfExists("config", filepath.Join(homeDir, ".klarityconfig.yaml"), false)

	if p, err := cache.DefaultPath(); err != nil {
		warnings = append(warnings, fmt.Sprintf("  ✗ cache:   resolving path: %v", err))
	} else {
		addIfExists("cache", p, false)
	}

	if p, err := cache.LogPath(); err != nil {
		warnings = append(warnings, fmt.Sprintf("  ✗ log:     resolving path: %v", err))
	} else {
		addIfExists("log", p, false)
	}

	// Binary: prefer PATH (symlinks resolved so the real file is removed),
	// otherwise the first common install location that exists.
	if bin, err := uninstallLookPath("klarity"); err == nil {
		if resolved, err := filepath.EvalSymlinks(bin); err == nil {
			bin = resolved
		}
		addIfExists("binary", bin, true)
	} else {
		for _, p := range uninstallBinaryCandidates(homeDir) {
			if _, err := os.Stat(p); err == nil {
				targets = append(targets, uninstallTarget{Label: "binary", Path: p, Binary: true})
				break
			}
		}
	}

	return targets, warnings
}

// confirmUninstallPrompt asks the user to confirm. Defaults to No.
func confirmUninstallPrompt(n int) (bool, error) {
	confirmed := false
	prompt := huh.NewConfirm().
		Title(fmt.Sprintf("Delete these %s? This cannot be undone.", pluralise(n, "file"))).
		Affirmative("Yes, uninstall").
		Negative("No").
		Value(&confirmed)
	if err := huh.NewForm(huh.NewGroup(prompt)).Run(); err != nil {
		return false, err
	}
	return confirmed, nil
}

// executeUninstall removes each target and prints a per-item result.
func executeUninstall(out, errOut io.Writer, targets []uninstallTarget) error {
	removed, failed := 0, 0
	for _, t := range targets {
		if err := removeFile(t.Path); err != nil {
			fmt.Fprintf(errOut, "  ✗ %-7s %s — %v\n", t.Label+":", t.Path, err)
			if t.Binary {
				fmt.Fprintf(errOut, "    (try: sudo rm %s)\n", t.Path)
			}
			failed++
			continue
		}
		fmt.Fprintf(out, "  ✓ removed %-7s %s\n", t.Label+":", t.Path)
		removed++
	}

	fmt.Fprintln(out)
	if failed > 0 {
		fmt.Fprintf(out, "Uninstall completed with %d error(s). %d item(s) removed.\n", failed, removed)
		return fmt.Errorf("uninstall incomplete — %s", pluralise(failed, "item"))
	}
	fmt.Fprintf(out, "klarity uninstalled. %s removed.\n", pluralise(removed, "item"))
	fmt.Fprintln(out, "Run 'klarity init' after reinstalling to reconfigure.")
	return nil
}

func removeFile(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil // already gone — not an error
	}
	return err
}

func pluralise(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, strings.TrimSuffix(noun, "s"))
}

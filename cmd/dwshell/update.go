package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/porech/dwshell/internal/update"
	"golang.org/x/term"
)

func updateConfig(args []string) string {
	for i, a := range args {
		if strings.HasPrefix(a, "--config=") {
			return strings.TrimPrefix(a, "--config=")
		}
		if a == "--config" && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// Automatic offers are interactive only. Scripts, JSON, help and version retain
// their exact output/latency; startup errors never prevent a DWService command.
func automaticUpdates(ctx context.Context, args []string, command string) (bool, int) {
	if command == "update" || command == "help" || command == "version" || command == "" || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stderr.Fd())) {
		return false, 0
	}
	for _, a := range args {
		if a == "--json" || strings.HasPrefix(a, "--json=") || a == "--help" || a == "-h" || a == "-c" || strings.HasPrefix(a, "-c=") {
			return false, 0
		}
	}
	if os.Getenv("DWSHELL_NO_UPDATE") != "" {
		return false, 0
	}
	code := runUpdate(ctx, []string{"--startup", "--config=" + updateConfig(args)})
	if code == 10 {
		return true, 0
	}
	return code != 0, code
}

func runUpdate(ctx context.Context, args []string) int {
	fs := newFlags("update")
	var check, yes, enable, disable, reset, startup bool
	var skip, config, account string
	fs.BoolVar(&check, "check", false, "only check; never install")
	fs.BoolVar(&yes, "yes", false, "install without prompting (portable builds only)")
	fs.BoolVar(&enable, "enable", false, "enable startup checks")
	fs.BoolVar(&disable, "disable", false, "disable startup checks")
	fs.BoolVar(&reset, "reset-skip", false, "ask again for skipped releases")
	fs.BoolVar(&startup, "startup", false, "internal interactive startup check")
	fs.StringVar(&skip, "skip", "", "skip a stable version")
	fs.StringVar(&config, "config", "", "config path (update preferences kept separately)")
	fs.StringVar(&account, "account", "", "unused; updates are account independent")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		return fail("update takes no positional arguments")
	}
	choices := 0
	for _, v := range []bool{check, yes, enable, disable, reset, skip != ""} {
		if v {
			choices++
		}
	}
	if choices > 1 {
		return fail("choose only one update action")
	}
	path, err := update.PreferencesPath(config)
	if err != nil {
		return fail("%v", err)
	}
	prefs, err := update.Load(path)
	if err != nil {
		if startup {
			return 0
		}
		return fail("update preferences: %v", err)
	}
	if enable || disable || reset || skip != "" {
		if enable {
			prefs.Disabled = false
		}
		if disable {
			prefs.Disabled = true
		}
		if reset {
			prefs.SkippedVersion = ""
		}
		if skip != "" {
			if !update.Stable(skip) {
				return fail("skip needs a stable x.y.z version")
			}
			prefs.SkippedVersion = strings.TrimPrefix(skip, "v")
		}
		if err := update.Save(path, prefs); err != nil {
			return fail("%v", err)
		}
		fmt.Fprintln(os.Stderr, "Update preferences saved.")
		return 0
	}
	if startup && prefs.Disabled {
		return 0
	}
	// Manual checks/updates bypass opt-outs without resetting saved preferences.
	checkPrefs := prefs
	if !startup {
		checkPrefs = update.Preferences{}
	}
	current := version
	if current == "" {
		current = strings.Fields(versionString())[0]
	}
	if !update.Stable(current) {
		if !startup {
			fmt.Fprintln(os.Stderr, "Updates disabled for development/prerelease builds.")
		}
		return 0
	}
	errorPath := path + ".error"
	if b, err := os.ReadFile(errorPath); err == nil {
		fmt.Fprintf(os.Stderr, "Previous update failed: %s\n", b)
		_ = os.Remove(errorPath)
	}
	timeout := 30 * time.Second
	if startup {
		timeout = 3 * time.Second
	}
	offer, err := update.Check(ctx, update.HTTPClient(timeout), current, checkPrefs)
	if err != nil {
		if startup {
			return 0
		}
		return fail("update check: %v", err)
	}
	if offer == nil {
		if !startup {
			fmt.Fprintln(os.Stderr, "No newer stable release available for this platform.")
		}
		return 0
	}
	fmt.Fprintf(os.Stderr, "dwshell %s is available (installed: %s).\n", offer.Version, current)
	exe, err := update.Executable()
	if err != nil {
		return fail("%v", err)
	}
	if manager := update.Manager(exe); manager != "" {
		fmt.Fprintln(os.Stderr, "This installation is managed; update with:\n  "+manager)
		return 0
	}
	if check {
		fmt.Fprintln(os.Stderr, "Install with: dwshell update")
		return 0
	}
	if !yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return fail("no TTY; use update --check or update --yes")
		}
		fmt.Fprint(os.Stderr, "Update now? [y]es / [N]ot now / [s]kip version / [d]on't ask again: ")
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(answer)) {
		case "y", "yes":
		case "s", "skip":
			prefs.SkippedVersion = offer.Version
			if err := update.Save(path, prefs); err != nil {
				return fail("%v", err)
			}
			return 0
		case "d", "disable":
			prefs.Disabled = true
			if err := update.Save(path, prefs); err != nil {
				return fail("%v", err)
			}
			return 0
		default:
			return 0
		}
	}
	// Ensure a durable helper-error directory exists before handing off on Windows.
	if err := update.Save(path, prefs); err != nil {
		return fail("%v", err)
	}
	fmt.Fprintln(os.Stderr, "Downloading and verifying update…")
	if err := update.Install(ctx, update.HTTPClient(5*time.Minute), *offer, exe, errorPath); err != nil {
		return fail("update: %v", err)
	}
	if runtime.GOOS == "windows" {
		fmt.Fprintln(os.Stderr, "Verified update staged; replacement will finish after exit.")
	} else {
		fmt.Fprintln(os.Stderr, "Update installed.")
	}
	fmt.Fprintln(os.Stderr, "Run dwshell again. No remote command has been executed or replayed.")
	if startup {
		return 10
	}
	return 0
}

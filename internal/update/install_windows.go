package update

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func replacePreferences(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
func ps(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
func installBinary(binary []byte, exe, errorPath string) error {
	// Sibling directory keeps the replacement on the same filesystem and private.
	dir, err := os.MkdirTemp(filepath.Dir(exe), ".dwshell-update-")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(dir)
		}
	}()
	staged := filepath.Join(dir, "dwshell.exe")
	if err := os.WriteFile(staged, binary, 0700); err != nil {
		return err
	}
	script := filepath.Join(dir, "install.ps1")
	backup := filepath.Join(dir, "previous.exe")
	// No elevation, no restart/replay of user commands. Failures are durable and
	// reported on the next interactive startup (as in ActionLay).
	body := fmt.Sprintf("\ufeff"+`$ErrorActionPreference = 'Stop'
try {
    Wait-Process -Id %d -ErrorAction SilentlyContinue
    Move-Item -LiteralPath %s -Destination %s
    try { Move-Item -LiteralPath %s -Destination %s }
    catch { Move-Item -LiteralPath %s -Destination %s; throw }
} catch {
    [IO.File]::WriteAllText(%s, $_.ToString())
} finally {
    if (Test-Path -LiteralPath %s) { Remove-Item -LiteralPath %s -Recurse -Force -ErrorAction SilentlyContinue }
}
`, os.Getpid(), ps(exe), ps(backup), ps(staged), ps(exe), ps(backup), ps(exe), ps(errorPath), ps(exe), ps(dir))
	if err := os.WriteFile(script, []byte(body), 0600); err != nil {
		return err
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	c := exec.Command(filepath.Join(system, "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if err := c.Start(); err != nil {
		return err
	}
	_ = c.Process.Release()
	keep = true
	return nil
}

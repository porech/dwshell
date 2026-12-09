// Package update implements ActionLay's opt-in installation of stable releases:
// startup offer, later/skip/disable preferences, pinned assets and SHA-256, and
// staged replacement. Package-manager-owned executables are never overwritten.
package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

const repository = "https://github.com/porech/dwshell"
const API = "https://api.github.com/repos/porech/dwshell/releases/latest"
const maxArchive = 64 << 20
const maxBinary = 128 << 20

// GoReleaser archives set this marker explicitly. A stable module version alone
// does not prove go install: Go also records stable versions for tagged builds.
var distribution string

func goInstalled(bi *debug.BuildInfo, source string) bool {
	if source == "archive" || bi == nil || bi.Main.Path != "github.com/porech/dwshell" || !Stable(bi.Main.Version) {
		return false
	}
	for _, setting := range bi.Settings {
		if setting.Key == "vcs.revision" && setting.Value != "" {
			return false
		}
	}
	return true
}

var stable = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func versionParts(v string) ([3]uint64, bool) {
	var p [3]uint64
	m := stable.FindStringSubmatch(v)
	if m == nil {
		return p, false
	}
	for i := range p {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil {
			return p, false
		}
		p[i] = n
	}
	return p, true
}

// Stable excludes source builds, prereleases and local metadata builds.
func Stable(v string) bool { _, ok := versionParts(v); return ok }
func newer(remote, current string) bool {
	r, ok := versionParts(remote)
	if !ok {
		return false
	}
	c, ok := versionParts(current)
	if !ok {
		return false
	}
	for i := range r {
		if r[i] != c[i] {
			return r[i] > c[i]
		}
	}
	return false
}

type Preferences struct {
	Disabled       bool   `json:"disabled"`
	SkippedVersion string `json:"skipped_version,omitempty"`
}

func Load(path string) (Preferences, error) {
	var p Preferences
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(b, &p)
	return p, err
}
func Save(path string, p Preferences) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".update-prefs-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	b, err := json.MarshalIndent(p, "", "  ")
	if err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return replacePreferences(f.Name(), path)
}

// PreferencesPath deliberately never reads or writes the DWService session.
func PreferencesPath(config string) (string, error) {
	if config != "" {
		return config + ".updates.json", nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "dwshell", "updates.json"), nil
}

type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}
type Release struct {
	Tag        string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []Asset `json:"assets"`
}
type Offer struct {
	Version string
	Asset   Asset
}

func assetName(v, platform, arch string) string {
	ext := ".tar.gz"
	if platform == "windows" {
		ext = ".zip"
	}
	return fmt.Sprintf("dwshell_%s_%s_%s%s", v, platform, arch, ext)
}

func Select(r Release, current string, prefs Preferences, platform, arch string) (*Offer, error) {
	if prefs.Disabled || r.Draft || r.Prerelease || !strings.HasPrefix(r.Tag, "v") || !newer(r.Tag, current) {
		return nil, nil
	}
	v := strings.TrimPrefix(r.Tag, "v")
	if v == prefs.SkippedVersion {
		return nil, nil
	}
	name := assetName(v, platform, arch)
	for _, a := range r.Assets {
		if a.Name != name {
			continue
		}
		if a.URL != repository+"/releases/download/"+r.Tag+"/"+name {
			return nil, fmt.Errorf("unexpected release URL")
		}
		digest, err := hex.DecodeString(strings.TrimPrefix(a.Digest, "sha256:"))
		if !strings.HasPrefix(a.Digest, "sha256:") || err != nil || len(digest) != sha256.Size {
			return nil, fmt.Errorf("missing or invalid release checksum")
		}
		if a.Size <= 0 || a.Size > maxArchive {
			return nil, fmt.Errorf("invalid release size")
		}
		return &Offer{v, a}, nil
	}
	return nil, nil
}

func HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		req.Header.Del("Authorization") // Never forward an optional API credential on redirects.
		if len(via) >= 10 || req.URL.Scheme != "https" {
			return fmt.Errorf("unsafe release redirect")
		}
		return nil
	}}
}
func get(ctx context.Context, client *http.Client, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "dwshell-updater")
	req.Header.Set("Accept", "application/vnd.github+json")
	// Optional for CI/shared-IP rate limits, never required for normal use. Send
	// only to the exact release API endpoint, never to downloads or other hosts.
	if url == API {
		if token := os.Getenv("DWSHELL_GITHUB_TOKEN"); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release server: HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("release response too large")
	}
	return b, nil
}
func Check(ctx context.Context, client *http.Client, current string, p Preferences) (*Offer, error) {
	if p.Disabled || !Stable(current) {
		return nil, nil
	}
	b, err := get(ctx, client, API, 2<<20)
	if err != nil {
		return nil, err
	}
	var r Release
	if err = json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return Select(r, current, p, runtime.GOOS, runtime.GOARCH)
}

// ManagedCommand probes ownership of this resolved executable, not whether a
// package manager happens to be installed. A portable copy remains portable.
func ManagedCommand(exe, platform string, run func(string, ...string) bool) string {
	lower := strings.ToLower(filepath.ToSlash(exe))
	if strings.Contains(lower, "/caskroom/dwshell/") {
		return "brew upgrade --cask dwshell"
	}
	if strings.Contains(lower, "/cellar/dwshell/") {
		return "brew upgrade dwshell"
	}
	if platform == "windows" {
		if strings.Contains(lower, "/scoop/apps/dwshell/") {
			return "scoop update dwshell"
		}
		for _, key := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
			root := strings.TrimSuffix(strings.ToLower(filepath.ToSlash(os.Getenv(key))), "/")
			if root != "" && lower == root+"/dwshell/dwshell.exe" {
				return "Download the new MSI from " + repository + "/releases/latest and run: msiexec /i <downloaded-dwshell.msi>"
			}
		}
	}
	if platform == "linux" {
		for _, p := range []struct {
			program string
			args    []string
			command string
		}{
			{"dpkg-query", []string{"-S", exe}, "sudo apt update && sudo apt install --only-upgrade dwshell"},
			{"rpm", []string{"-qf", exe}, "sudo dnf upgrade dwshell (or: sudo yum update dwshell)"},
			{"pacman", []string{"-Qo", exe}, "sudo pacman -Syu"},
			{"apk", []string{"info", "--who-owns", exe}, "sudo apk upgrade dwshell"},
		} {
			if run(p.program, p.args...) {
				return p.command
			}
		}
	}
	return ""
}
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}
func Manager(exe string) string {
	if bi, ok := debug.ReadBuildInfo(); ok && goInstalled(bi, distribution) {
		return "go install github.com/porech/dwshell/cmd/dwshell@latest"
	}
	return ManagedCommand(exe, runtime.GOOS, func(program string, args ...string) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		// Do not lose package ownership merely because a script has a minimal PATH.
		for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
			absolute := filepath.Join(dir, program)
			if _, err := os.Stat(absolute); err == nil {
				return exec.CommandContext(ctx, absolute, args...).Run() == nil
			}
		}
		return exec.CommandContext(ctx, program, args...).Run() == nil
	})
}

func extract(b []byte, platform string) ([]byte, error) {
	name := "dwshell"
	if platform == "windows" {
		name += ".exe"
	}
	var found []byte
	accept := func(r io.Reader) error {
		if found != nil {
			return fmt.Errorf("duplicate executable in archive")
		}
		var err error
		found, err = io.ReadAll(io.LimitReader(r, maxBinary+1))
		if err != nil {
			return err
		}
		if len(found) == 0 || len(found) > maxBinary {
			return fmt.Errorf("invalid executable size")
		}
		return nil
	}
	if platform == "windows" {
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, err
		}
		for _, f := range z.File {
			if f.Name == name {
				if !f.Mode().IsRegular() {
					return nil, fmt.Errorf("non-regular executable")
				}
				r, err := f.Open()
				if err != nil {
					return nil, err
				}
				err = accept(r)
				r.Close()
				if err != nil {
					return nil, err
				}
			}
		}
	} else {
		gz, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			if h.Name == name {
				if h.Typeflag != tar.TypeReg {
					return nil, fmt.Errorf("non-regular executable")
				}
				if err := accept(tr); err != nil {
					return nil, err
				}
			}
		}
	}
	if found == nil {
		return nil, fmt.Errorf("archive has no %s", name)
	}
	valid := false
	if len(found) >= 4 {
		switch platform {
		case "linux":
			valid = bytes.Equal(found[:4], []byte{0x7f, 'E', 'L', 'F'})
		case "windows":
			valid = bytes.HasPrefix(found, []byte("MZ"))
		case "darwin":
			valid = bytes.Equal(found[:4], []byte{0xcf, 0xfa, 0xed, 0xfe}) || bytes.Equal(found[:4], []byte{0xce, 0xfa, 0xed, 0xfe}) || bytes.Equal(found[:4], []byte{0xca, 0xfe, 0xba, 0xbe})
		}
	}
	if !valid {
		return nil, fmt.Errorf("invalid %s executable", platform)
	}
	return found, nil
}

// Install verifies the full archive before extracting ONLY the executable. It
// rechecks ownership before staging, never escalates privileges and never replays
// a remote command. Windows finishes replacement after this process exits.
func Install(ctx context.Context, client *http.Client, offer Offer, exe, errorPath string) error {
	if command := Manager(exe); command != "" {
		return fmt.Errorf("managed installation: %s", command)
	}
	// Revalidate all metadata, even if a caller constructed the offer itself.
	r := Release{Tag: "v" + offer.Version, Assets: []Asset{offer.Asset}}
	selected, err := Select(r, "0.0.0", Preferences{}, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	if selected == nil {
		return fmt.Errorf("invalid update offer")
	}
	b, err := get(ctx, client, offer.Asset.URL, offer.Asset.Size)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	if int64(len(b)) != offer.Asset.Size || !strings.EqualFold(offer.Asset.Digest, fmt.Sprintf("sha256:%x", sum)) {
		return fmt.Errorf("release checksum or size mismatch")
	}
	if command := Manager(exe); command != "" {
		return fmt.Errorf("managed installation: %s", command)
	}
	binary, err := extract(b, runtime.GOOS)
	if err != nil {
		return err
	}
	return installBinary(binary, exe, errorPath)
}

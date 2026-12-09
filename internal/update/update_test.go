package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func release(v string) Release {
	name := assetName(v, runtime.GOOS, runtime.GOARCH)
	return Release{Tag: "v" + v, Assets: []Asset{{name, repository + "/releases/download/v" + v + "/" + name, 100, "sha256:" + strings.Repeat("a", 64)}}}
}
func TestStableSelection(t *testing.T) {
	for _, v := range []string{"1.9.0", "1.8.9", "1.10.0-beta.1", "1.10.0+build", "01.10.0", "x", "18446744073709551616.0.0"} {
		got, err := Select(release(v), "1.9.0", Preferences{}, runtime.GOOS, runtime.GOARCH)
		if err != nil || got != nil {
			t.Fatalf("%s: %v %v", v, got, err)
		}
	}
	for _, current := range []string{"1.9.0", "v1.9.0"} {
		got, err := Select(release("1.10.0"), current, Preferences{}, runtime.GOOS, runtime.GOARCH)
		if err != nil || got == nil {
			t.Fatalf("numeric semver: %v %v", got, err)
		}
	}
	for _, prefs := range []Preferences{{Disabled: true}, {SkippedVersion: "1.10.0"}} {
		got, _ := Select(release("1.10.0"), "1.9.0", prefs, runtime.GOOS, runtime.GOARCH)
		if got != nil {
			t.Fatal("opt out ignored")
		}
	}
	for _, kind := range []string{"draft", "prerelease", "missing asset", "dev current"} {
		r := release("1.10.0")
		current := "1.9.0"
		switch kind {
		case "draft":
			r.Draft = true
		case "prerelease":
			r.Prerelease = true
		case "missing asset":
			r.Assets = nil
		case "dev current":
			current = "dev"
		}
		got, _ := Select(r, current, Preferences{}, runtime.GOOS, runtime.GOARCH)
		if got != nil {
			t.Fatal(kind)
		}
	}
	for _, mutation := range []func(*Asset){func(a *Asset) { a.URL = "https://evil.example/" }, func(a *Asset) { a.Digest = "" }, func(a *Asset) { a.Digest = "sha256:xyz" }, func(a *Asset) { a.Size = 0 }, func(a *Asset) { a.Size = maxArchive + 1 }} {
		r := release("1.10.0")
		mutation(&r.Assets[0])
		if _, err := Select(r, "1.9.0", Preferences{}, runtime.GOOS, runtime.GOARCH); err == nil {
			t.Fatal("unsafe metadata accepted")
		}
	}
}
func TestPackageOwnership(t *testing.T) {
	for _, tc := range []struct{ platform, path, owner, want string }{
		{"linux", "/usr/bin/dwshell", "dpkg-query", "sudo apt update && sudo apt install --only-upgrade dwshell"},
		{"linux", "/usr/bin/dwshell", "rpm", "sudo dnf upgrade dwshell (or: sudo yum update dwshell)"},
		{"linux", "/usr/bin/dwshell", "pacman", "sudo pacman -Syu"},
		{"linux", "/usr/bin/dwshell", "apk", "sudo apk upgrade dwshell"},
		{"linux", "/home/me/dwshell", "", ""},
		{"darwin", "/opt/homebrew/Caskroom/dwshell/1.4.2/dwshell", "", "brew upgrade --cask dwshell"},
		{"windows", "C:/Users/me/scoop/apps/dwshell/current/dwshell.exe", "", "scoop update dwshell"},
		{"windows", "C:/portable/dwshell.exe", "", ""},
	} {
		t.Run(tc.owner+tc.path, func(t *testing.T) {
			got := ManagedCommand(tc.path, tc.platform, func(name string, args ...string) bool {
				if len(args) == 0 || args[len(args)-1] != tc.path {
					t.Fatal("not checking THIS executable")
				}
				return name == tc.owner
			})
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
	t.Setenv("ProgramFiles", "C:/Program Files")
	if got := ManagedCommand("C:/Program Files/dwshell/dwshell.exe", "windows", nil); !strings.Contains(got, "msiexec") {
		t.Fatal(got)
	}
}
func TestPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new", "updates.json")
	p, err := Load(path)
	if err != nil || p.Disabled {
		t.Fatal(p, err)
	}
	for _, want := range []Preferences{{true, "1.5.0"}, {false, ""}} {
		if err := Save(path, want); err != nil {
			t.Fatal(err)
		}
		got, err := Load(path)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatal(got, err)
		}
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("corruption ignored")
	}
	got, _ := PreferencesPath("private/session.json")
	if got != "private/session.json.updates.json" {
		t.Fatal(got)
	}
}
func archive(platform, name string, binary []byte, link bool) []byte {
	var b bytes.Buffer
	if platform == "windows" {
		z := zip.NewWriter(&b)
		h := &zip.FileHeader{Name: name}
		if link {
			h.SetMode(os.ModeSymlink | 0777)
		}
		w, _ := z.CreateHeader(h)
		w.Write(binary)
		z.Close()
	} else {
		gz := gzip.NewWriter(&b)
		tr := tar.NewWriter(gz)
		kind := byte(tar.TypeReg)
		if link {
			kind = tar.TypeSymlink
		}
		size := int64(len(binary))
		if link {
			size = 0
		}
		tr.WriteHeader(&tar.Header{Name: name, Mode: 0755, Size: size, Typeflag: kind})
		if !link {
			tr.Write(binary)
		}
		tr.Close()
		gz.Close()
	}
	return b.Bytes()
}
func TestExtract(t *testing.T) {
	for _, tc := range []struct {
		platform, name string
		magic          []byte
	}{{"linux", "dwshell", []byte{0x7f, 'E', 'L', 'F'}}, {"darwin", "dwshell", []byte{0xcf, 0xfa, 0xed, 0xfe}}, {"windows", "dwshell.exe", []byte{'M', 'Z', 0, 0}}} {
		b := archive(tc.platform, tc.name, tc.magic, false)
		got, err := extract(b, tc.platform)
		if err != nil || !bytes.Equal(got, tc.magic) {
			t.Fatal(tc, err)
		}
		for _, name := range []string{"../../" + tc.name, "/" + tc.name, "dir/" + tc.name} {
			if _, err := extract(archive(tc.platform, name, tc.magic, false), tc.platform); err == nil {
				t.Fatal("unsafe path accepted")
			}
		}
		if _, err := extract(archive(tc.platform, tc.name, tc.magic, true), tc.platform); err == nil {
			t.Fatal("symlink accepted")
		}
		if _, err := extract(archive(tc.platform, tc.name, []byte("invalid"), false), tc.platform); err == nil {
			t.Fatal("invalid executable accepted")
		}
		if _, err := extract(b[:len(b)/2], tc.platform); err == nil {
			t.Fatal("truncated archive accepted")
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func clientWith(b []byte, status int) *http.Client {
	return &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(b)), Header: make(http.Header)}, nil
	})}
}
func TestHTTPFailuresAndOptOut(t *testing.T) {
	if _, err := get(context.Background(), clientWith([]byte("12345"), 200), API, 4); err == nil {
		t.Fatal("size cap ignored")
	}
	if _, err := get(context.Background(), clientWith(nil, 429), API, 4); err == nil {
		t.Fatal("HTTP status ignored")
	}
	for _, tc := range []struct {
		v string
		p Preferences
	}{{"dev", Preferences{}}, {"1.0.0", Preferences{Disabled: true}}} {
		c := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) { t.Fatal("opt-out caused network"); return nil, nil })}
		if _, err := Check(context.Background(), c, tc.v, tc.p); err != nil {
			t.Fatal(err)
		}
	}
	c := HTTPClient(time.Second)
	req, _ := http.NewRequest("GET", "http://example.test", nil)
	if c.CheckRedirect(req, nil) == nil {
		t.Fatal("HTTP redirect allowed")
	}
}
func TestInstallRejectsTampering(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "portable")
	os.WriteFile(exe, []byte("original"), 0755)
	for _, b := range [][]byte{[]byte("tampered"), []byte("short")} {
		r := release("99.0.0")
		r.Assets[0].Size = int64(len(b))
		r.Assets[0].Digest = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("trusted!")))
		err := Install(context.Background(), clientWith(b, 200), Offer{"99.0.0", r.Assets[0]}, exe, exe+".error")
		if err == nil {
			t.Fatal("checksum bypass")
		}
		got, _ := os.ReadFile(exe)
		if string(got) != "original" {
			t.Fatal("original changed")
		}
	}
}

// Runs the native replacement path, including Windows's post-exit helper,
// without touching the actual test executable or any user installation.
func TestNativeReplacement(t *testing.T) {
	t.Setenv("PATH", "")
	dir := t.TempDir()
	exe := filepath.Join(dir, "portable")
	original, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, original, 0755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		newExe := exe + ".exe"
		if err := os.Rename(exe, newExe); err != nil {
			t.Fatal(err)
		}
		exe = newExe
	}
	child := exec.Command(exe, "-test.run=^TestInstallerChild$")
	child.Env = append(os.Environ(), "DWSHELL_TEST_TARGET="+exe)
	if b, err := child.CombinedOutput(); err != nil {
		t.Fatalf("child: %v %s", err, b)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile(exe)
		if string(b) == "new" {
			return
		}
		if b, err := os.ReadFile(exe + ".error"); err == nil {
			t.Fatalf("helper: %s", b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("replacement not completed")
}
func TestInstallerChild(t *testing.T) {
	exe := os.Getenv("DWSHELL_TEST_TARGET")
	if exe == "" {
		t.Skip("subprocess only")
	}
	if err := installBinary([]byte("new"), exe, exe+".error"); err != nil {
		t.Fatal(err)
	}
}

func TestManagedInstallNeverDownloads(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "Caskroom", "dwshell", "1.0.0", "dwshell")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("managed"), 0755); err != nil {
		t.Fatal(err)
	}
	c := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("managed installation downloaded an update")
		return nil, nil
	})}
	r := release("99.0.0")
	if err := Install(context.Background(), c, Offer{"99.0.0", r.Assets[0]}, exe, exe+".error"); err == nil {
		t.Fatal("managed replacement allowed")
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "managed" {
		t.Fatal("managed binary changed")
	}
}

func TestNativeDpkgOwnership(t *testing.T) {
	exe := os.Getenv("DWSHELL_TEST_DPKG_EXE")
	if exe == "" {
		t.Skip("requires CI package fixture")
	}
	if runtime.GOOS != "linux" {
		t.Fatal("Linux fixture on another platform")
	}
	t.Setenv("PATH", "")
	if command := Manager(exe); !strings.Contains(command, "apt install --only-upgrade dwshell") {
		t.Fatal(command)
	}
	r := release("99.0.0")
	c := &http.Client{Transport: transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("APT installation downloaded an update")
		return nil, nil
	})}
	before, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := Install(context.Background(), c, Offer{"99.0.0", r.Assets[0]}, exe, exe+".error"); err == nil {
		t.Fatal("APT replacement allowed")
	}
	after, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("package changed", err)
	}
	portable := filepath.Join(t.TempDir(), "dwshell")
	os.WriteFile(portable, before, 0755)
	if command := Manager(portable); command != "" {
		t.Fatal("portable copy mistaken for APT installation", command)
	}
}

func TestGoInstallProvenance(t *testing.T) {
	for _, tc := range []struct {
		name, version, source, revision string
		want                            bool
	}{
		{"module proxy go install", "v1.4.3", "", "", true},
		{"tagged source build", "v1.4.3", "", "2cd02e4", false},
		{"release archive with VCS", "v1.4.3", "archive", "2cd02e4", false},
		{"release archive without VCS", "v1.4.3", "archive", "", false},
		{"development", "(devel)", "", "", false},
		{"pseudo-version", "v1.4.3-0.20261209163749-fdabeeb52025", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bi := &debug.BuildInfo{Main: debug.Module{Path: "github.com/porech/dwshell", Version: tc.version}}
			if tc.revision != "" {
				bi.Settings = []debug.BuildSetting{{Key: "vcs.revision", Value: tc.revision}}
			}
			if got := goInstalled(bi, tc.source); got != tc.want {
				t.Fatalf("goInstalled=%v want %v", got, tc.want)
			}
		})
	}
}

func TestOptionalTokenOnlyForExactAPI(t *testing.T) {
	t.Setenv("DWSHELL_GITHUB_TOKEN", "test-token")
	for _, url := range []string{API, repository + "/releases/download/v1.4.4/asset", "https://api.github.com/other", "https://example.invalid/"} {
		c := &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			want := ""
			if url == API {
				want = "Bearer test-token"
			}
			if got := r.Header.Get("Authorization"); got != want {
				t.Fatalf("credential scope mismatch for %s", url)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
		})}
		if _, err := get(context.Background(), c, url, 10); err != nil {
			t.Fatal(err)
		}
	}
	req, _ := http.NewRequest("GET", "https://api.github.com/redirect", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	if err := HTTPClient(time.Second).CheckRedirect(req, nil); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("Authorization") != "" {
		t.Fatal("credential forwarded on redirect")
	}
}

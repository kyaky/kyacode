package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCompareOrdersCleanTagsOnly(t *testing.T) {
	cases := []struct {
		a, b string
		cmp  int
		ok   bool
	}{
		{"v0.2.3", "v0.2.3", 0, true},
		{"v0.2.3", "v0.2.10", -1, true},
		{"v1.0.0", "v0.9.9", 1, true},
		{"v0.0.0-dev", "v0.2.3", 0, false},
		{"v0.2.3", "0.2.3", 0, false},
		{"v0.2", "v0.2.3", 0, false},
		{"v99999999999999999999.0.0", "v0.2.3", 0, false},
		{"v1234567890.0.0", "v0.2.3", 0, false},
		{"v999999999.0.0", "v0.2.3", 1, true},
	}
	for _, c := range cases {
		cmp, ok := Compare(c.a, c.b)
		if cmp != c.cmp || ok != c.ok {
			t.Errorf("Compare(%q, %q) = %d, %v; want %d, %v", c.a, c.b, cmp, ok, c.cmp, c.ok)
		}
	}
}

func TestSourceOverrideAdmitsHTTPSOrLoopbackOnly(t *testing.T) {
	for _, tc := range []struct {
		val, want string
		bad       bool
	}{
		{"", AssetSource, false},
		{"https://mirror.example/kyacode/", "https://mirror.example/kyacode", false},
		{"http://127.0.0.1:8080/k", "http://127.0.0.1:8080/k", false},
		{"http://localhost:1/k", "http://localhost:1/k", false},
		{"http://mirror.example/k", "", true},
		{"ftp://mirror.example/k", "", true},
		{"not a url", "", true},
		{"https://user:secret@mirror.example/k", "", true},
		{"https://mirror.example/k?token=x", "", true},
		{"https://mirror.example/k#frag", "", true},
	} {
		t.Setenv(EnvAssetSource, tc.val)
		got, err := Source()
		if tc.bad {
			if err == nil {
				t.Errorf("%s=%q: got %q, want a refusal", EnvAssetSource, tc.val, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s=%q: got %q, %v; want %q", EnvAssetSource, tc.val, got, err, tc.want)
		}
	}
}

func TestAssetNameFollowsTheReleaseGrammar(t *testing.T) {
	if got := AssetName("linux", "arm64"); got != "kyacode-linux-arm64" {
		t.Errorf("linux/arm64 = %q", got)
	}
	if got := AssetName("windows", "amd64"); got != "kyacode-windows-amd64.exe" {
		t.Errorf("windows/amd64 = %q", got)
	}
}

// dist is a fake distribution origin: files by path.
func dist(t *testing.T, files map[string]string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func sum(b string) string {
	s := sha256.Sum256([]byte(b))
	return hex.EncodeToString(s[:])
}

func TestLatestReadsAndValidatesTheMarker(t *testing.T) {
	s := dist(t, map[string]string{"/k/latest": "v0.2.3\n", "/bad/latest": "<html>oops</html>", "/huge/latest": "v99999999999999999999.0.0\n"})
	if tag, err := Latest(context.Background(), s.URL+"/k"); err != nil || tag != "v0.2.3" {
		t.Fatalf("Latest = %q, %v; want v0.2.3", tag, err)
	}
	if _, err := Latest(context.Background(), s.URL+"/bad"); err == nil || !strings.Contains(err.Error(), "not a vX.Y.Z tag") {
		t.Fatalf("err = %v, want the marker-shape refusal", err)
	}
	if _, err := Latest(context.Background(), s.URL+"/huge"); err == nil || !strings.Contains(err.Error(), "not a vX.Y.Z tag") {
		t.Fatalf("err = %v, want an unorderable marker refused", err)
	}
	if _, err := Latest(context.Background(), s.URL+"/missing"); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("err = %v, want the 404", err)
	}
}

func TestFetchVerifiesBeforeReturning(t *testing.T) {
	bin := "binary-bytes"
	s := dist(t, map[string]string{
		"/k/v0.2.3/kyacode-linux-amd64":        bin,
		"/k/v0.2.3/kyacode-linux-amd64.sha256": sum(bin) + "  kyacode-linux-amd64\n",
		"/k/v0.2.4/kyacode-linux-amd64":        bin + "tampered",
		"/k/v0.2.4/kyacode-linux-amd64.sha256": sum(bin) + "  kyacode-linux-amd64\n",
		"/k/v0.2.5/kyacode-linux-amd64":        bin,
		"/k/v0.2.5/kyacode-linux-amd64.sha256": sum(bin) + "  kyacode-darwin-arm64\n",
		"/k/v0.2.6/kyacode-linux-amd64":        bin,
		"/k/v0.2.6/kyacode-linux-amd64.sha256": sum(bin) + "\n",
		"/k/v0.2.7/kyacode-linux-amd64":        bin,
		"/k/v0.2.7/kyacode-linux-amd64.sha256": sum(bin) + "  kyacode-linux-amd64\n" + sum("x") + "  kyacode-linux-amd64\n",
		"/k/v0.2.8/kyacode-linux-amd64":        bin,
		"/k/v0.2.8/kyacode-linux-amd64.sha256": sum(bin) + " *kyacode-linux-amd64\r\n",
	})
	base := s.URL + "/k"
	got, err := Fetch(context.Background(), base, "v0.2.3", "kyacode-linux-amd64")
	if err != nil || string(got) != bin {
		t.Fatalf("Fetch = %q, %v; want the verified bytes", got, err)
	}
	if _, err := Fetch(context.Background(), base, "v0.2.4", "kyacode-linux-amd64"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err = %v, want the checksum refusal", err)
	}
	if _, err := Fetch(context.Background(), base, "v0.2.5", "kyacode-linux-amd64"); err == nil || !strings.Contains(err.Error(), "names") {
		t.Fatalf("err = %v, want the sidecar-name refusal", err)
	}
	if _, err := Fetch(context.Background(), base, "v0.2.6", "kyacode-linux-amd64"); err == nil || !strings.Contains(err.Error(), "is not") {
		t.Fatalf("err = %v, want a nameless sidecar refused", err)
	}
	if _, err := Fetch(context.Background(), base, "v0.2.7", "kyacode-linux-amd64"); err == nil || !strings.Contains(err.Error(), "2 records") {
		t.Fatalf("err = %v, want a two-record sidecar refused", err)
	}
	if got, err := Fetch(context.Background(), base, "v0.2.8", "kyacode-linux-amd64"); err != nil || string(got) != bin {
		t.Fatalf("binary-mode CRLF sidecar: %q, %v; want accepted", got, err)
	}
	if _, err := Fetch(context.Background(), base, "v0.2.3", "kyacode-plan9-amd64"); err == nil || !strings.Contains(err.Error(), "publishes no kyacode-plan9-amd64") {
		t.Fatalf("err = %v, want the missing-platform sentence", err)
	}
	if _, err := Fetch(context.Background(), base, "../etc", "kyacode-linux-amd64"); err == nil {
		t.Fatal("a non-tag must be refused before any request")
	}
}

// fakeRelease is an executable that answers `version` with the given
// output (a shell script: POSIX only).
func fakeRelease(out string) string {
	return "#!/bin/sh\nprintf '%s' '" + out + "'\n"
}

func posixOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake release binary is a shell script")
	}
}

func TestInstalledVersionReadsTheTrueFirstLine(t *testing.T) {
	posixOnly(t)
	dir := t.TempDir()
	for _, tc := range []struct {
		out, want string
		bad       bool
	}{
		{"kyacode v0.2.3\n", "v0.2.3", false},
		{"kyacode v0.2.3\r\nextra\n", "v0.2.3", false},
		{"\nkyacode v0.2.3\n", "", true},
		{"kyacode v0.2.3 extra\n", "", true},
		{"something else\n", "", true},
	} {
		p := filepath.Join(dir, "probe")
		os.Remove(p)
		if err := os.WriteFile(p, []byte(fakeRelease(tc.out)), 0o755); err != nil {
			t.Fatal(err)
		}
		got, err := InstalledVersion(context.Background(), p)
		if tc.bad != (err != nil) || got != tc.want {
			t.Errorf("output %q: got %q, %v; want %q (bad=%v)", tc.out, got, err, tc.want, tc.bad)
		}
	}
}

func TestLockIsExclusive(t *testing.T) {
	target := filepath.Join(t.TempDir(), "kyacode")
	release, err := Lock(target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(target); err == nil || !strings.Contains(err.Error(), "another kyacode update") {
		t.Fatalf("second lock: %v, want the in-flight refusal", err)
	}
	release()
	release2, err := Lock(target)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	release2()

	// A lock file left by a killed update holds no OS lock: it is taken
	// over, never a reason to ask the user to delete it.
	if err := os.WriteFile(target+lockSuffix, []byte("12345\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	release3, err := Lock(target)
	if err != nil {
		t.Fatalf("a leftover unlocked lock file must be reclaimed: %v", err)
	}
	release3()
	if _, err := os.Stat(target + lockSuffix); !os.IsNotExist(err) {
		t.Errorf("release left the lock file behind: %v", err)
	}
}

// The owner check reads the real stat type: a matching owner is a no-op,
// never a silent skip (owner() must see through FileInfo.Sys()).
func TestMatchOwnerReadsTheRealOwner(t *testing.T) {
	posixOnly(t)
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fi, err := os.Stat(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := matchOwner(b, fi); err != nil {
		t.Fatalf("same-owner files: %v", err)
	}
}

// A transport failure after a redirect must not print the hop's URL: a
// signed CDN link's query would land in terminals and CI logs.
func TestDownloadErrorsRedactRedirectURLs(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:1/blob?sig=TOPSECRET", http.StatusFound)
	}))
	t.Cleanup(s.Close)
	_, err := Latest(context.Background(), s.URL+"/k")
	if err == nil {
		t.Fatal("want a transport failure")
	}
	if strings.Contains(err.Error(), "TOPSECRET") || strings.Contains(err.Error(), "/blob") {
		t.Errorf("error %q leaks the redirect URL", err)
	}

	// An unparseable Location (Go quotes it into its error) must not leak
	// either.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://[::1]:namedport/blob?sig=TOPSECRET")
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(bad.Close)
	if _, err := Latest(context.Background(), bad.URL+"/k"); err == nil || strings.Contains(err.Error(), "TOPSECRET") {
		t.Errorf("error %v leaks an unparseable redirect Location", err)
	}
	if !strings.Contains(err.Error(), s.URL+"/k/latest") {
		t.Errorf("error %q must name the configured URL", err)
	}
}

// dirNames lists a directory's entries by name.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestInstallSwapsOnlyAVerifiedRunnableBinary(t *testing.T) {
	posixOnly(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "kyacode")
	if err := os.WriteFile(target, []byte(fakeRelease("kyacode v0.2.2\n")), 0o700); err != nil {
		t.Fatal(err)
	}
	// A user file that merely looks like a backup is never touched.
	if err := os.WriteFile(target+".old", []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Install(context.Background(), target, []byte(fakeRelease("kyacode v0.2.1\n")), "v0.2.3", "linux"); err == nil || !strings.Contains(err.Error(), "refusing to install") {
		t.Fatalf("err = %v, want the version-mismatch refusal", err)
	}
	if b, _ := os.ReadFile(target); string(b) != fakeRelease("kyacode v0.2.2\n") {
		t.Fatalf("target changed after a refused install: %q", b)
	}
	if names := dirNames(t, dir); len(names) != 2 {
		t.Fatalf("directory after a refused install = %v, want only the target and the user's file", names)
	}

	if err := Install(context.Background(), target, []byte(fakeRelease("kyacode v0.2.3\n")), "v0.2.3", "linux"); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if b, _ := os.ReadFile(target); string(b) != fakeRelease("kyacode v0.2.3\n") {
		t.Fatalf("target = %q, want the new release", b)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0o700 {
		t.Errorf("target mode %v, want the installed 0700 carried over exactly", fi.Mode().Perm())
	}
	if b, err := os.ReadFile(target + ".old"); err != nil || string(b) != "mine" {
		t.Errorf("the user's kyacode.old was disturbed: %q, %v", b, err)
	}
	if names := dirNames(t, dir); len(names) != 2 {
		t.Fatalf("directory after install = %v, want no staged leftovers", names)
	}
}

// The windows swap (move the running binary aside, place the new one,
// restore on failure) driven on any OS through the rename seam.
func TestInstallWindowsSwapRestoresOnFailure(t *testing.T) {
	posixOnly(t)
	setup := func(t *testing.T) (string, string) {
		dir := t.TempDir()
		target := filepath.Join(dir, "kyacode.exe")
		if err := os.WriteFile(target, []byte(fakeRelease("kyacode v0.2.2\n")), 0o755); err != nil {
			t.Fatal(err)
		}
		return dir, target
	}
	newBin := []byte(fakeRelease("kyacode v0.2.3\n"))
	t.Cleanup(func() { rename = os.Rename })

	t.Run("success leaves only the new binary", func(t *testing.T) {
		rename = os.Rename
		dir, target := setup(t)
		if err := Install(context.Background(), target, newBin, "v0.2.3", "windows"); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(target); string(b) != string(newBin) {
			t.Fatalf("target = %q", b)
		}
		if names := dirNames(t, dir); len(names) != 1 {
			t.Fatalf("directory = %v, want the target alone (the moved-aside copy removable here)", names)
		}
	})

	t.Run("placement failure restores the previous binary", func(t *testing.T) {
		dir, target := setup(t)
		calls := 0
		rename = func(from, to string) error {
			calls++
			if calls == 2 {
				return errors.New("injected placement failure")
			}
			return os.Rename(from, to)
		}
		err := Install(context.Background(), target, newBin, "v0.2.3", "windows")
		if err == nil || !strings.Contains(err.Error(), "previous binary was restored") {
			t.Fatalf("err = %v, want the restored sentence", err)
		}
		if b, _ := os.ReadFile(target); string(b) != fakeRelease("kyacode v0.2.2\n") {
			t.Fatalf("target = %q, want the previous binary back", b)
		}
		if names := dirNames(t, dir); len(names) != 1 {
			t.Fatalf("directory = %v, want the target alone", names)
		}
	})

	t.Run("placement and restore failure names the moved-aside copy", func(t *testing.T) {
		dir, target := setup(t)
		calls := 0
		rename = func(from, to string) error {
			calls++
			if calls >= 2 {
				return errors.New("injected failure")
			}
			return os.Rename(from, to)
		}
		err := Install(context.Background(), target, newBin, "v0.2.3", "windows")
		if err == nil || !strings.Contains(err.Error(), target+oldSuffix) {
			t.Fatalf("err = %v, want the recovery path named", err)
		}
		if b, _ := os.ReadFile(target + oldSuffix); string(b) != fakeRelease("kyacode v0.2.2\n") {
			t.Fatalf("moved-aside copy = %q, want the previous binary", b)
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("target should be absent in this failure, stat err = %v", err)
		}
		if names := dirNames(t, dir); len(names) != 1 {
			t.Fatalf("directory = %v, want only the moved-aside copy (staged file removed)", names)
		}
		rename = os.Rename
		CleanMovedAside(target)
		if names := dirNames(t, dir); len(names) != 0 {
			t.Fatalf("CleanMovedAside left %v", names)
		}
	})
}

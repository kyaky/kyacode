package shim

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"kyacode/internal/harness/sandbox"
)

// TestMain doubles the test binary as a do-nothing engine: a spawn with
// the child marker exits 0 at once, so runGatewayEngine can run a real
// child on every CI runner.
func TestMain(m *testing.M) {
	if os.Getenv("KYACODE_SHIM_TEST_CHILD") == "1" {
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestMacEngineSyntax pins the engine row's macOS path grammar on every
// runner: only the exact bundled-engine path of an accepted app passes.
func TestMacEngineSyntax(t *testing.T) {
	apps := []string{"/Applications/ChatGPT.app", "/Users/u/Applications/ChatGPT.app"}
	for _, ok := range []string{
		"/Applications/ChatGPT.app" + MacDesktopEngineSuffix,
		"/Users/u/Applications/ChatGPT.app" + MacDesktopEngineSuffix,
	} {
		if err := macEngineSyntax(ok, apps); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for name, bad := range map[string]string{
		"unset":          "",
		"relative":       "Applications/ChatGPT.app" + MacDesktopEngineSuffix,
		"unclean":        "/Applications/ChatGPT.app/Contents/../Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex",
		"another app":    "/tmp/ChatGPT.app" + MacDesktopEngineSuffix,
		"not the engine": "/Applications/ChatGPT.app/Contents/MacOS/ChatGPT",
		"windows form":   `C:\Applications\ChatGPT.app` + MacDesktopEngineSuffix,
	} {
		if err := macEngineSyntax(bad, apps); err == nil {
			t.Errorf("%s: %q accepted", name, bad)
		}
	}
}

// TestDesktopEnvMode pins the macOS mode decision: gateway only on a
// POSITIVE profile match.
func TestDesktopEnvMode(t *testing.T) {
	profile := "/Users/u/.kyacode/codex-gui-electron"
	env := func(kv map[string]string) func(string) string {
		return func(k string) string { return kv[k] }
	}
	if mode, _ := desktopEnvMode(env(nil), profile); mode != desktopModeNone {
		t.Fatalf("no marker: mode %d", mode)
	}
	if mode, _ := desktopEnvMode(env(map[string]string{EnvDesktopProfile: profile + "x"}), profile); mode != desktopModeNone {
		t.Fatalf("a different profile selected mode %d", mode)
	}
	if mode, _ := desktopEnvMode(env(map[string]string{EnvDesktopProfile: ""}), ""); mode != desktopModeNone {
		t.Fatalf("an unresolvable profile matched an empty marker (mode %d)", mode)
	}
	if mode, _ := desktopEnvMode(env(map[string]string{EnvDesktopProfile: profile}), profile); mode != desktopModeGateway {
		t.Fatalf("marker: mode %d", mode)
	}
}

// TestMacDesktopTargetReadsTheVerifiedRecord pins the engine the key
// goes to: only the desktop home's record, and only when it is the
// bundled engine of an accepted app, a regular file reached through no
// symlink. The environment cannot name it.
func TestMacDesktopTargetReadsTheVerifiedRecord(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("macOS paths are POSIX; the grammar is pinned by TestMacEngineSyntax")
	}
	root := t.TempDir()
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r // macOS temp dirs live behind /var -> /private/var
	}
	t.Setenv("HOME", root)
	home := filepath.Join(root, ".kyacode", DesktopHomeName)
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "ChatGPT.app")
	engine := app + MacDesktopEngineSuffix
	if err := os.MkdirAll(filepath.Dir(engine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "Linked.app")
	if err := os.Symlink(app, link); err != nil {
		t.Fatal(err)
	}
	prev := MacDesktopApps
	MacDesktopApps = func() []string { return []string{app, link, filepath.Join(root, "Gone.app")} }
	t.Cleanup(func() { MacDesktopApps = prev })

	if _, _, err := macDesktopTarget(); err == nil {
		t.Fatal("no record resolved an engine")
	}
	t.Setenv(EnvDesktopProfile, "x") // the environment never names the engine
	if err := saveVerified(t, home, engine); err != nil {
		t.Fatal(err)
	}
	h, e, err := macDesktopTarget()
	if err != nil || h != home || e != engine {
		t.Fatalf("target = %q %q %v", h, e, err)
	}
	// The engine replaced after verification: same path, another file.
	if err := os.Remove(engine); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine, []byte("swapped"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := macDesktopTarget(); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatalf("a replaced engine was accepted: %v", err)
	}
	if err := saveVerified(t, home, engine); err != nil {
		t.Fatal(err)
	}
	if _, _, err := macDesktopTarget(); err != nil {
		t.Fatalf("re-verified engine: %v", err)
	}
	writeRecord := func(engine, fp string) {
		t.Helper()
		b := []byte(`{"engine":"` + engine + `","fingerprint":"` + fp + `"}`)
		if err := os.WriteFile(filepath.Join(home, desktopEngineRecordName), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fp, _ := engineFingerprint(engine)
	for name, bad := range map[string]string{
		"through a symlinked bundle": link + MacDesktopEngineSuffix,
		"missing":                    filepath.Join(root, "Gone.app") + MacDesktopEngineSuffix,
		"outside the accepted apps":  filepath.Join(root, "Other.app") + MacDesktopEngineSuffix,
	} {
		writeRecord(bad, fp)
		if _, _, err := macDesktopTarget(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	writeRecord(engine, "")
	if _, _, err := macDesktopTarget(); err == nil {
		t.Error("a record without a fingerprint was accepted")
	}
	if err := os.Remove(engine); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(engine, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveVerified(t, home, engine); err != nil {
		t.Fatal(err)
	}
	if _, _, err := macDesktopTarget(); err == nil {
		t.Error("a directory at the engine path was accepted")
	}
	if left, _ := filepath.Glob(filepath.Join(home, "*.tmp")); len(left) > 0 {
		t.Errorf("temp files left: %v", left)
	}
}

// saveVerified records engine with its current fingerprint (what a
// passing signature check would hand SaveDesktopEngine).
func saveVerified(t *testing.T, home, engine string) error {
	t.Helper()
	fp, err := VerifiedEngine(engine, func(string) error { return nil })
	if err != nil {
		return err
	}
	return SaveDesktopEngine(home, engine, fp)
}

// TestVerifiedEngineCatchesAnUpdateMidCheck pins the verification
// window: an engine replaced while its signature is checked, or after
// the check but before the record is written, is never recorded.
func TestVerifiedEngineCatchesAnUpdateMidCheck(t *testing.T) {
	dir := t.TempDir()
	engine := filepath.Join(dir, "codex")
	if err := os.WriteFile(engine, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	n := 0
	replace := func() {
		n++
		os.Remove(engine)
		// A different length each time: the non-POSIX fingerprint is
		// size and modification time only.
		if err := os.WriteFile(engine, []byte("v2"+strings.Repeat("x", n)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := VerifiedEngine(engine, func(string) error { replace(); return nil }); err == nil {
		t.Fatal("an engine replaced during the check was reported verified")
	}
	fp, err := VerifiedEngine(engine, func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	replace()
	if err := SaveDesktopEngine(dir, engine, fp); err == nil {
		t.Fatal("an engine replaced after the check was recorded")
	}
	if _, err := os.Stat(filepath.Join(dir, desktopEngineRecordName)); !os.IsNotExist(err) {
		t.Fatal("a refused record was written")
	}
}

// TestStartupProbesSkipOnlyTheLease pins the probe rule through the
// desktop dispatch entry the shim's Run uses, with the installed app's
// real argv shapes and a held lease: every probe runs beside the live
// server; a second resident server is refused; exec-server is refused.
func TestStartupProbesSkipOnlyTheLease(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, ".kyacode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".kyacode", "token"), []byte("sk-test-123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	gw := filepath.Join(home, ".kyacode", DesktopHomeName)
	if err := os.MkdirAll(gw, 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := sandbox.AcquireLease(gw)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("KYACODE_SHIM_TEST_CHILD", "1")
	target := func() (string, string, error) { return gw, self, nil }
	var failed []string
	fail := func(format string, args ...any) int {
		failed = append(failed, fmt.Sprintf(format, args...))
		return 1
	}
	// The app's base argv (ChatGPT.app 26.1201.41126), then each probe.
	base := []string{"-c", "features.code_mode_host=true", "app-server", "--analytics-default-enabled"}
	// The app spawns three probes at once from r = [print, client-info,
	// json]: the transport base+r, sign-out base+r+[--startup-sign-out],
	// and OAuth base+[--startup-oauth]+r[1:] (early-bootstrap-687).
	r := []string{"--print-startup-config", "--startup-client-info", `{"name":"Codex Desktop","version":"26.1201.41126"}`}
	probes := [][]string{
		append(append([]string{}, base...), r...),
		append(append(append([]string{}, base...), r...), "--startup-sign-out"),
		append(append(append([]string{}, base...), "--startup-oauth"), r[1:]...),
	}
	for _, argv := range probes {
		if code := runDesktopGateway(fail, argv, target); code != 0 {
			t.Fatalf("probe %v beside the live server exited %d (%v)", argv, code, failed)
		}
	}
	if code := runDesktopGateway(fail, base, target); code == 0 {
		t.Fatal("a second resident server ran while the lease was held")
	}
	if len(failed) != 1 || !strings.Contains(failed[0], "lease") {
		t.Fatalf("refusal = %v", failed)
	}
	if code := runDesktopGateway(fail, append(append([]string{}, base...), "--startup-oauth-x"), target); code == 0 {
		t.Fatal("a flag that merely starts like a probe flag skipped the lease")
	}
	if code := runDesktopGateway(fail, []string{"exec-server", "--startup-oauth"}, target); code == 0 {
		t.Fatal("exec-server ran in gateway mode")
	}
}

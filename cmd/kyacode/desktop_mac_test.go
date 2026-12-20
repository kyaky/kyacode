package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"kyacode/internal/claude3p"
	"kyacode/internal/gatewaytest"
	"kyacode/internal/shim"
)

// macDesktopFixture is a temp HOME holding a fake ChatGPT.app with its
// bundled engine, a token and a loopback gateway, with every macOS seam
// pointed at the fixture (the CI runners are Linux and Windows).
type macDesktopFixture struct {
	home, app, engine string
	launched          [][]string
	running           bool
	shell             loginShellCLIPath
	verified          []string
	probeEnv          []string
	badSignature      bool
}

func newMacDesktopFixture(t *testing.T) *macDesktopFixture {
	t.Helper()
	f := &macDesktopFixture{home: t.TempDir()}
	t.Setenv("HOME", f.home)
	t.Setenv("USERPROFILE", f.home)
	gw := gatewaytest.Models(t, "sk-test-123456", []string{"glm-5.3-flash", "qwen3.8-27b"})
	t.Setenv("KYA_GATEWAY", gw.URL)
	t.Setenv("KYA_GATEWAY_INSECURE", "1")
	if err := os.MkdirAll(filepath.Join(f.home, ".kyacode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.home, ".kyacode", "token"), []byte("sk-test-123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.app = filepath.Join(f.home, "Applications", "ChatGPT.app")
	f.engine = f.app + shim.MacDesktopEngineSuffix
	if err := os.MkdirAll(filepath.Dir(f.engine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.engine, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	swap(t, &codexDesktopAppCandidates, func() []string {
		return []string{filepath.Join(f.home, "Missing.app"), f.app}
	})
	swap(t, &codexDesktopBundleIDOf, func(string) (string, error) { return codexDesktopBundleID, nil })
	swap(t, &codexDesktopLaunch, func(args []string) error {
		f.launched = append(f.launched, args)
		return nil
	})
	swap(t, &codexDesktopInstanceRunning, func(string) (bool, error) { return f.running, nil })
	swap(t, &codexDesktopLoginShellCLIPath, func(env []string) loginShellCLIPath {
		f.probeEnv = env
		return f.shell
	})
	swap(t, &codexDesktopLaunchdCLIPath, func() string { return "" })
	swap(t, &codexDesktopVerifyEngine, func(e string) error {
		f.verified = append(f.verified, e)
		if f.badSignature {
			return os.ErrPermission
		}
		return nil
	})
	return f
}

func swap[T any](t *testing.T, p *T, v T) {
	t.Helper()
	prev := *p
	*p = v
	t.Cleanup(func() { *p = prev })
}

// TestDesktopMacOnBuildsTheHomeWithoutAnEditor pins `codex-desktop on
// [model]` on macOS: without a model the first chat gateway model is
// pinned; with one, the home is written with that pin; the shim is
// installed, and neither the editor's runtime record nor its enable flag
// is touched.
func TestDesktopMacOnBuildsTheHomeWithoutAnEditor(t *testing.T) {
	f := newMacDesktopFixture(t)
	var out bytes.Buffer
	ch := channels{stdout: &out, stderr: &out}
	if err := cmdDesktopMac("on", nil, ch); err != nil {
		t.Fatalf("on without a model: %v\n%s", err, out.String())
	}
	home := filepath.Join(f.home, ".kyacode", shim.DesktopHomeName)
	cfg, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), `"glm-5.3-flash"`) {
		t.Errorf("config.toml does not pin the default first chat model:\n%s", cfg)
	}
	if err := cmdDesktopMac("on", []string{"  "}, ch); err == nil || !strings.Contains(err.Error(), "empty <model>") {
		t.Fatalf("a blank model was accepted: %v", err)
	}
	if err := cmdDesktopMac("on", []string{"qwen3.8-27b"}, ch); err != nil {
		t.Fatalf("on: %v\n%s", err, out.String())
	}
	cfg, err = os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), `"qwen3.8-27b"`) {
		t.Errorf("config.toml does not pin the model:\n%s", cfg)
	}
	if strings.Contains(string(cfg), "sk-test-123456") {
		t.Error("the key landed in the home")
	}
	dst, _ := shim.ExePath()
	if _, err := os.Stat(dst); err != nil {
		t.Errorf("shim not installed: %v", err)
	}
	if p, _ := shim.EnableFlagPath(); fileExistsT(p) {
		t.Error("desktop on set the editor enable flag")
	}
	if p, _ := shim.RuntimeRecordPath(); fileExistsT(p) {
		t.Error("desktop on wrote the editor runtime record")
	}
	if !strings.Contains(out.String(), f.engine) {
		t.Errorf("output does not name the bundled engine:\n%s", out.String())
	}
}

// TestDesktopMacOpenLaunchesAnIsolatedInstance pins the launch: a home
// is required; the instance starts through `open -n` with its own
// profile, the shim as its engine override, the gateway home and the
// two shim rows; and an rc-file CODEX_CLI_PATH export is refused.
func TestDesktopMacOpenLaunchesAnIsolatedInstance(t *testing.T) {
	f := newMacDesktopFixture(t)
	var out bytes.Buffer
	ch := channels{stdout: &out, stderr: &out}
	if err := cmdDesktopMac("open", nil, ch); err == nil || !strings.Contains(err.Error(), "kyacode codex-desktop on") {
		t.Fatalf("open without a home: %v", err)
	}
	if err := cmdDesktopMac("on", []string{"glm-5.3-flash"}, ch); err != nil {
		t.Fatal(err)
	}
	if err := cmdDesktopMac("open", []string{"glm-5.3-flash"}, ch); err == nil {
		t.Fatal("open accepted a model")
	}
	if err := cmdDesktopMac("open", nil, ch); err != nil {
		t.Fatalf("open: %v", err)
	}
	if len(f.launched) != 1 {
		t.Fatalf("launches = %v", f.launched)
	}
	args := f.launched[0]
	profile := shim.ElectronProfileDirValue()
	shimExe, _ := shim.ExePath()
	home := filepath.Join(f.home, ".kyacode", shim.DesktopHomeName)
	want := []string{"-n", "-a", f.app,
		"--env", "CODEX_CLI_PATH=" + shimExe,
		"--env", "CODEX_ELECTRON_USER_DATA_PATH=" + profile,
		"--env", "CODEX_HOME=" + home,
		"--env", shim.EnvDesktopProfile + "=" + profile,
		"--args", "--user-data-dir=" + profile,
	}
	if !slices.Equal(args, want) {
		t.Fatalf("open args\n got %q\nwant %q", args, want)
	}
	for _, a := range args {
		if strings.Contains(a, "sk-test-123456") || strings.Contains(a, f.engine) {
			t.Fatalf("the launch environment carries %q (the key and the engine never ride it)", a)
		}
	}
	var rec struct{ Engine string }
	if b, err := os.ReadFile(filepath.Join(home, "desktop-engine.json")); err != nil || json.Unmarshal(b, &rec) != nil || rec.Engine != f.engine {
		t.Fatalf("engine record = %+v, %v", rec, err)
	}
	// The shell probe saw exactly the instance's launch rows.
	for _, kv := range []string{"CODEX_CLI_PATH=" + shimExe, "CODEX_HOME=" + home, shim.EnvDesktopProfile + "=" + profile, "CODEX_ELECTRON_USER_DATA_PATH=" + profile} {
		if !slices.Contains(f.probeEnv, kv) {
			t.Errorf("probe env lacks %s", kv)
		}
	}
	if len(f.verified) != 2 || f.verified[1] != f.engine {
		t.Fatalf("signature checks = %v, want one at on and one at open", f.verified)
	}
	// A bad signature at open: nothing launches.
	f.badSignature = true
	if err := cmdDesktopMac("open", nil, ch); err == nil {
		t.Fatal("open launched an engine that failed its signature check")
	}
	if len(f.launched) != 1 {
		t.Fatal("a bad signature still launched")
	}
	f.badSignature = false

	for _, v := range []string{"/opt/homebrew/bin/codex", ""} {
		f.shell = loginShellCLIPath{set: true, value: v}
		if err := cmdDesktopMac("open", nil, ch); err == nil || !strings.Contains(err.Error(), "CODEX_CLI_PATH") {
			t.Fatalf("an rc-file CODEX_CLI_PATH=%q was not refused: %v", v, err)
		}
	}
	if len(f.launched) != 1 {
		t.Fatal("a refused open still launched")
	}
	// The shell leaving the shim path alone passes; a failed probe
	// warns and launches.
	// An exported profile row that differs: the shim would not see the
	// gateway instance, so open refuses.
	f.shell = loginShellCLIPath{set: true, value: shimExe, profileSet: true, profile: "/elsewhere"}
	if err := cmdDesktopMac("open", nil, ch); err == nil || !strings.Contains(err.Error(), shim.EnvDesktopProfile) {
		t.Fatalf("a foreign profile export was not refused: %v", err)
	}
	f.shell = loginShellCLIPath{set: true, value: shimExe, profileSet: true, profile: profile}
	if err := cmdDesktopMac("open", nil, ch); err != nil {
		t.Fatal(err)
	}
	f.shell = loginShellCLIPath{err: os.ErrDeadlineExceeded}
	out.Reset()
	if err := cmdDesktopMac("open", nil, ch); err != nil || !strings.Contains(out.String(), "warning: could not check your login shell") {
		t.Fatalf("a failed probe: %v\n%s", err, out.String())
	}
	if len(f.launched) != 3 {
		t.Fatalf("launches = %d, want 3", len(f.launched))
	}
}

// TestDesktopMacOpenRefusesAStaleGateway pins the shared drift guard on
// the macOS route: a home built for one gateway is refused by open after
// the configured gateway changes, and status names the rebuild command.
func TestDesktopMacOpenRefusesAStaleGateway(t *testing.T) {
	f := newMacDesktopFixture(t)
	var out bytes.Buffer
	ch := channels{stdout: &out, stderr: &out}
	if err := cmdDesktopMac("on", []string{"glm-5.3-flash"}, ch); err != nil {
		t.Fatal(err)
	}
	gw2 := gatewaytest.Models(t, "sk-test-123456", []string{"glm-5.3-flash", "qwen3.8-27b"})
	t.Setenv("KYA_GATEWAY", gw2.URL)
	if err := cmdDesktopMac("open", nil, ch); err == nil || !strings.Contains(err.Error(), "was built for") || !strings.Contains(err.Error(), "kyacode codex-desktop on") {
		t.Fatalf("open on a stale home: %v", err)
	}
	if len(f.launched) != 0 {
		t.Fatal("a stale home launched")
	}
	out.Reset()
	if err := cmdDesktopMac("status", nil, ch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "gateway:  STALE") {
		t.Errorf("status does not flag the stale home:\n%s", out.String())
	}
	// Rebuilding with the new gateway and reopening is the documented
	// recovery path.
	if err := cmdDesktopMac("on", []string{"qwen3.8-27b"}, ch); err != nil {
		t.Fatalf("rebuild on the new gateway: %v", err)
	}
	out.Reset()
	if err := cmdDesktopMac("status", nil, ch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "gateway:  current") {
		t.Errorf("status after rebuild:\n%s", out.String())
	}
	if err := cmdDesktopMac("open", nil, ch); err != nil {
		t.Fatalf("open after rebuild: %v", err)
	}
	if len(f.launched) != 1 {
		t.Fatalf("launches = %d, want 1", len(f.launched))
	}
}

// TestDesktopMacAppDiscovery pins the app lookup: a bundle with another
// identifier is skipped and named, and a Codex bundle without its engine
// is refused.
func TestDesktopMacAppDiscovery(t *testing.T) {
	f := newMacDesktopFixture(t)
	swap(t, &codexDesktopBundleIDOf, func(string) (string, error) { return "com.openai.chat", nil })
	if _, _, err := codexDesktopApp(); err == nil || !strings.Contains(err.Error(), "com.openai.chat") {
		t.Fatalf("a foreign bundle id: %v", err)
	}
	swap(t, &codexDesktopBundleIDOf, func(string) (string, error) { return codexDesktopBundleID, nil })
	if err := os.Remove(f.engine); err != nil {
		t.Fatal(err)
	}
	if _, _, err := codexDesktopApp(); err == nil || !strings.Contains(err.Error(), "no bundled engine") {
		t.Fatalf("a bundle without its engine: %v", err)
	}
	swap(t, &codexDesktopAppCandidates, func() []string { return nil })
	if _, _, err := codexDesktopApp(); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("no app: %v", err)
	}
}

// TestDesktopMacOffAndStatusChangeNothing pins that off and status are
// read-only on macOS.
func TestDesktopMacOffAndStatusChangeNothing(t *testing.T) {
	f := newMacDesktopFixture(t)
	f.running = true
	var out bytes.Buffer
	ch := channels{stdout: &out, stderr: &out}
	if err := cmdDesktopMac("off", nil, ch); err != nil {
		t.Fatal(err)
	}
	if err := cmdDesktopMac("status", nil, ch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "nothing to unwire") || !strings.Contains(out.String(), "gateway instance is running") {
		t.Errorf("output:\n%s", out.String())
	}
	if len(f.launched) != 0 {
		t.Fatal("off/status launched something")
	}
	if fileExistsT(filepath.Join(f.home, ".kyacode", shim.DesktopHomeName)) {
		t.Fatal("off/status created the home")
	}
}

// TestClaudeDesktopOpenMacRefusesARunningApp pins the macOS launch: the
// app picks its mode once at launch, so a running instance is refused
// rather than silently brought forward first-party.
func TestClaudeDesktopOpenMacRefusesARunningApp(t *testing.T) {
	// Isolate the app's directories first: the developer's own chooser
	// must never decide this test.
	root := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA"} {
		t.Setenv(k, root)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	swap(t, &claude3p.ManagedPrefsRoot, filepath.Join(root, "no-managed-prefs"))
	running, launches := true, 0
	swap(t, &claudeDesktopRunning, func() (bool, error) { return running, nil })
	swap(t, &claudeDesktopLaunchMac, func() error { launches++; return nil })
	var out bytes.Buffer
	ch := channels{stdout: &out, stderr: &out}
	if err := claudeDesktopOpenMac(ch); err == nil || !strings.Contains(err.Error(), "quit it first") {
		t.Fatalf("running app: %v", err)
	}
	if launches != 0 {
		t.Fatal("launched while running")
	}
	running = false
	if err := claudeDesktopOpenMac(ch); err != nil {
		t.Fatal(err)
	}
	if launches != 1 {
		t.Fatalf("launches = %d", launches)
	}
	if !strings.Contains(out.String(), "3P mode") {
		t.Fatalf("launch report:\n%s", out.String())
	}

	// A claude.ai choice in the app's chooser: the report must not claim
	// gateway mode.
	dir, err := claude3p.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "claude_desktop_config.json"), []byte(`{"deploymentMode":"1p"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := claudeDesktopOpenMac(ch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "FIRST-PARTY") || strings.Contains(out.String(), "3P mode") {
		t.Fatalf("1p launch report:\n%s", out.String())
	}
}

func fileExistsT(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// TestParseLoginShellEnv pins the probe's read of the app-shaped
// `env -0` block: unset, exported as "" and exported with a value, rc
// noise around the delimiters, and no answer at all.
func TestParseLoginShellEnv(t *testing.T) {
	block := func(vars ...string) []byte {
		return []byte("motd noise\x00_SHELL_ENV_DELIMITER_\x00" + strings.Join(vars, "\x00") + "\x00\x00_SHELL_ENV_DELIMITER_\x00trailer")
	}
	if r := parseLoginShellEnv(block("HOME=/u", "PATH=/bin"), "/bin/zsh"); r.set || r.err != nil {
		t.Errorf("unset: %+v", r)
	}
	if r := parseLoginShellEnv(block("CODEX_CLI_PATH="), "/bin/zsh"); !r.set || r.value != "" {
		t.Errorf("exported empty: %+v", r)
	}
	if r := parseLoginShellEnv(block("X_CODEX_CLI_PATH=/no", "CODEX_CLI_PATH=/opt/x/codex"), "/bin/zsh"); !r.set || r.value != "/opt/x/codex" || r.profileSet {
		t.Errorf("exported: %+v", r)
	}
	if r := parseLoginShellEnv(block("KYACODE_DESKTOP_PROFILE=/p"), "/bin/zsh"); !r.profileSet || r.profile != "/p" {
		t.Errorf("profile: %+v", r)
	}
	if r := parseLoginShellEnv([]byte("nothing"), "/bin/zsh"); r.err == nil {
		t.Errorf("no answer: %+v", r)
	}
}

// TestLoginShellProbeEnv pins the probe's environment: the launch rows
// replace any inherited value, the app's CODEX_SHELL and oh-my-zsh
// switches are added, everything else is inherited.
func TestLoginShellProbeEnv(t *testing.T) {
	env := loginShellProbeEnv(
		[]string{"PATH=/bin", "CODEX_CLI_PATH=/old", "CODEX_SHELL=0", "CODEX_HOME=/old/home"},
		[]string{"CODEX_CLI_PATH=/shim", "CODEX_HOME=/gw"})
	for _, want := range []string{"PATH=/bin", "CODEX_CLI_PATH=/shim", "CODEX_HOME=/gw", "CODEX_SHELL=1", "DISABLE_AUTO_UPDATE=true", "ZSH_TMUX_AUTOSTARTED=true", "ZSH_TMUX_AUTOSTART=false"} {
		if !slices.Contains(env, want) {
			t.Errorf("env lacks %s: %v", want, env)
		}
	}
	for _, bad := range []string{"CODEX_CLI_PATH=/old", "CODEX_SHELL=0", "CODEX_HOME=/old/home"} {
		if slices.Contains(env, bad) {
			t.Errorf("env keeps %s", bad)
		}
	}
}

// TestClaudeDesktopReportsDevicePolicyFirst pins the report order: a
// managed preference file outranks the app's own chooser (open) and the
// local index (off), so both report device policy, even with a 1p
// chooser that alone would have read FIRST-PARTY.
func TestClaudeDesktopReportsDevicePolicyFirst(t *testing.T) {
	root := t.TempDir()
	for _, k := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA"} {
		t.Setenv(k, root)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("USER", "u")
	managed := filepath.Join(root, "managed")
	if err := os.MkdirAll(managed, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(managed, "com.anthropic.claudefordesktop.plist"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	swap(t, &claude3p.ManagedPrefsRoot, managed)
	if runtime.GOOS != "darwin" {
		t.Skip("managed preference files are a macOS mechanism")
	}
	dir, err := claude3p.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "claude_desktop_config.json"), []byte(`{"deploymentMode":"1p"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if line := claudeDesktopLaunchedLine(); !strings.Contains(line, "managed preference") || strings.Contains(line, "FIRST-PARTY") {
		t.Fatalf("open report = %q", line)
	}
	if _, err := claude3p.Apply([]claude3p.Model{{Name: "anthropic/claude-x"}}, "https://g.example", "/k/kyacode"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := cmdClaudeDesktopOff(channels{stdout: &out, stderr: &out}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "device policy decides") || strings.Contains(out.String(), "sign-in screen") {
		t.Fatalf("off report = %q", out.String())
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kyacode/internal/gatewaytest"
	"kyacode/internal/harness"
	"kyacode/internal/harness/sandbox"
	"kyacode/internal/shim"
)

type desktopFixture struct {
	home, engine    string
	gwURL           string
	cur             string
	ours            bool
	registryOn      bool
	registryOff     bool
	launched        []string
	runtimeErr      error
	engineErr       error
	instanceRunning bool
}

func newDesktopFixture(t *testing.T) *desktopFixture {
	t.Helper()
	f := &desktopFixture{home: t.TempDir()}
	t.Setenv("HOME", f.home)
	t.Setenv("USERPROFILE", f.home)
	gw := gatewaytest.Models(t, "sk-test-123456", []string{"glm-5.3-flash", "qwen3.8-27b"})
	f.gwURL = gw.URL
	t.Setenv("KYA_GATEWAY", gw.URL)
	t.Setenv("KYA_GATEWAY_INSECURE", "1")
	if err := os.MkdirAll(filepath.Join(f.home, ".kyacode"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.home, ".kyacode", "token"), []byte("sk-test-123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.engine = filepath.Join(f.home, "managed", "codex.exe")
	if err := os.MkdirAll(filepath.Dir(f.engine), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.engine, []byte("managed-engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	swap(t, &desktopCLIPATHState, func() (string, bool, error) { return f.cur, f.ours, nil })
	swap(t, &desktopRegistryOn, func() error {
		f.registryOn = true
		exe, _ := shim.ExePath()
		f.cur, f.ours = exe, true
		return nil
	})
	swap(t, &desktopRegistryOff, func() error {
		f.registryOff = true
		f.cur, f.ours = "", false
		return nil
	})
	swap(t, &desktopManagedRuntime, func() (string, error) {
		if f.runtimeErr != nil {
			return "", f.runtimeErr
		}
		return f.engine, nil
	})
	swap(t, &desktopEngineCheck, func(home string) (string, error) {
		if f.engineErr != nil {
			return "", f.engineErr
		}
		return f.engine, nil
	})
	swap(t, &desktopAppExeResolve, func() (string, error) { return `C:\Apps\ChatGPT.exe`, nil })
	swap(t, &desktopGatewayRunning, func() (bool, error) { return f.instanceRunning, nil })
	swap(t, &desktopLaunchApp, func(exe, profile string) error {
		f.launched = append(f.launched, exe+" "+profile)
		return nil
	})
	return f
}

func desktopChannels() (channels, *bytes.Buffer) {
	var out bytes.Buffer
	return channels{stdout: &out, stderr: &out}, &out
}

func TestDesktopWindowsOnBuildsCurrentHomeAndOpenLaunches(t *testing.T) {
	f := newDesktopFixture(t)
	home, _ := shim.DesktopHomeDir()
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(`model = "old"
model_provider = "kya"

[model_providers.kya]
name = "Old Gateway"
base_url = "https://old.example/v1"

[desktop]
migratedFollowUpQueueToSteer = true
`), 0o600); err != nil {
		t.Fatal(err)
	}
	ch, out := desktopChannels()
	if err := cmdDesktopOn("qwen3.8-27b", ch); err != nil {
		t.Fatalf("on: %v\n%s", err, out.String())
	}
	cfg := string(mustReadFile(t, filepath.Join(home, "config.toml")))
	wantBase := `base_url = "` + harness.Endpoint{BaseURL: f.gwURL}.OpenAIBase() + `"`
	for _, want := range []string{`model = "qwen3.8-27b"`, wantBase, `name = "KYA Gateway"`, "[desktop]", "migratedFollowUpQueueToSteer = true"} {
		if !strings.Contains(cfg, want) {
			t.Errorf("desktop config.toml missing %q:\n%s", want, cfg)
		}
	}
	for _, bad := range []string{"old.example", "Old Gateway", `"old"`} {
		if strings.Contains(cfg, bad) {
			t.Errorf("desktop config.toml kept %q:\n%s", bad, cfg)
		}
	}
	// The desktop route owns its home: the editor's codex-gui home and
	// enable flag stay untouched.
	editorHome, _ := shim.HomeDir()
	if _, err := os.Stat(editorHome); !os.IsNotExist(err) {
		t.Errorf("the editor's codex-gui home was created: %v", err)
	}
	if p, _ := shim.EnableFlagPath(); fileExistsT(p) {
		t.Error("codex-desktop on set the editor enable flag")
	}
	var rec struct{ Engine, Fingerprint string }
	if err := json.Unmarshal(mustReadFile(t, filepath.Join(home, "desktop-engine.json")), &rec); err != nil || rec.Engine != f.engine || rec.Fingerprint == "" {
		t.Fatalf("engine record = %+v, %v", rec, err)
	}
	if !f.registryOn || !f.ours {
		t.Fatalf("registry wiring: on=%v ours=%v", f.registryOn, f.ours)
	}
	dst, _ := shim.ExePath()
	if _, err := os.Stat(dst); err != nil {
		t.Errorf("shim not installed: %v", err)
	}
	if !strings.Contains(out.String(), home) || !strings.Contains(out.String(), f.engine) {
		t.Errorf("on output does not name the home and engine:\n%s", out.String())
	}

	out.Reset()
	if err := cmdDesktopStatus(ch); err != nil {
		t.Fatal(err)
	}
	if s := out.String(); !strings.Contains(s, "home:     "+home) || !strings.Contains(s, "gateway:  current") {
		t.Errorf("status does not report the current desktop home:\n%s", s)
	}

	if err := cmdDesktopOpen(ch); err != nil {
		t.Fatalf("open: %v", err)
	}
	if len(f.launched) != 1 || !strings.HasPrefix(f.launched[0], `C:\Apps\ChatGPT.exe `+shim.ElectronProfileDirValue()) {
		t.Fatalf("launches = %v", f.launched)
	}
}

func TestDesktopWindowsOnRefusesWhileLeaseIsHeld(t *testing.T) {
	newDesktopFixture(t)
	ch, _ := desktopChannels()
	if err := cmdDesktopOn("qwen3.8-27b", ch); err != nil {
		t.Fatal(err)
	}
	home, _ := shim.DesktopHomeDir()
	lease, err := sandbox.AcquireLease(home)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	if err := cmdDesktopOn("glm-5.3-flash", ch); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("rebuild under a held lease: %v", err)
	}
	if cfg := string(mustReadFile(t, filepath.Join(home, "config.toml"))); !strings.Contains(cfg, `"qwen3.8-27b"`) || strings.Contains(cfg, `"glm-5.3-flash"`) {
		t.Fatalf("the refused rebuild changed the home:\n%s", cfg)
	}
}

func TestDesktopWindowsOpenRefusesAStaleGateway(t *testing.T) {
	f := newDesktopFixture(t)
	ch, out := desktopChannels()
	if err := cmdDesktopOn("qwen3.8-27b", ch); err != nil {
		t.Fatal(err)
	}
	gw2 := gatewaytest.Models(t, "sk-test-123456", []string{"glm-5.3-flash", "qwen3.8-27b"})
	t.Setenv("KYA_GATEWAY", gw2.URL)
	out.Reset()
	if err := cmdDesktopOpen(ch); err == nil || !strings.Contains(err.Error(), "was built for") || !strings.Contains(err.Error(), "kyacode codex-desktop on") {
		t.Fatalf("open on a stale home: %v", err)
	}
	if len(f.launched) != 0 {
		t.Fatal("a stale home launched")
	}
	out.Reset()
	if err := cmdDesktopStatus(ch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "gateway:  STALE") {
		t.Errorf("status does not flag the stale home:\n%s", out.String())
	}
	// Rebuilding for the new gateway clears the refusal.
	if err := cmdDesktopOn("glm-5.3-flash", ch); err != nil {
		t.Fatalf("rebuild on new gateway: %v", err)
	}
	if err := cmdDesktopOpen(ch); err != nil {
		t.Fatalf("open after rebuild: %v", err)
	}
	if len(f.launched) != 1 {
		t.Fatalf("launches = %v", f.launched)
	}
	home, _ := shim.DesktopHomeDir()
	cfg := string(mustReadFile(t, filepath.Join(home, "config.toml")))
	if !strings.Contains(cfg, `"glm-5.3-flash"`) || !strings.Contains(cfg, `base_url = "`+gw2.URL+`/v1"`) {
		t.Errorf("rebuilt home does not carry the new gateway/model:\n%s", cfg)
	}
}

func TestDesktopWindowsOpenRefusesAnUnusableEngineRecord(t *testing.T) {
	f := newDesktopFixture(t)
	ch, out := desktopChannels()
	if err := cmdDesktopOn("qwen3.8-27b", ch); err != nil {
		t.Fatal(err)
	}
	f.engineErr = fmt.Errorf("the desktop home records engine A, but the app's managed runtime is now B (an app update?) - quit this gateway instance and run `kyacode codex-desktop on` again")
	if err := cmdDesktopOpen(ch); err == nil || !strings.Contains(err.Error(), "managed runtime is now") {
		t.Fatalf("open with an unusable engine record: %v", err)
	}
	if len(f.launched) != 0 {
		t.Fatal("an unusable engine record still launched")
	}
	out.Reset()
	if err := cmdDesktopStatus(ch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "engine:   the desktop home records engine A") {
		t.Errorf("status does not report the unusable engine record:\n%s", out.String())
	}
}

func TestDesktopWindowsOpenRefusesWhileGatewayInstanceIsRunning(t *testing.T) {
	f := newDesktopFixture(t)
	ch, out := desktopChannels()
	if err := cmdDesktopOn("qwen3.8-27b", ch); err != nil {
		t.Fatal(err)
	}
	f.instanceRunning = true
	if err := cmdDesktopOpen(ch); err == nil || !strings.Contains(err.Error(), "already running") || !strings.Contains(err.Error(), "quit it fully") {
		t.Fatalf("open with a running gateway instance: %v", err)
	}
	if len(f.launched) != 0 {
		t.Fatal("open launched while a gateway instance was running")
	}
	out.Reset()
	if err := cmdDesktopStatus(ch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "instance: a gateway desktop instance is running") {
		t.Errorf("status does not report the running instance:\n%s", out.String())
	}
	f.instanceRunning = false
	if err := cmdDesktopOpen(ch); err != nil {
		t.Fatalf("open after quit: %v", err)
	}
	if len(f.launched) != 1 {
		t.Fatalf("launches = %v", f.launched)
	}
}

func TestDesktopWindowsOnRefusesAForeignRegistryBeforeTouchingTheHome(t *testing.T) {
	f := newDesktopFixture(t)
	f.cur, f.ours = `C:\foreign\codex.exe`, false
	ch, _ := desktopChannels()
	if err := cmdDesktopOn("qwen3.8-27b", ch); err == nil || !strings.Contains(err.Error(), "already set") {
		t.Fatalf("on with a foreign CODEX_CLI_PATH: %v", err)
	}
	home, _ := shim.DesktopHomeDir()
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("the refused on created the desktop home: %v", err)
	}
	if f.registryOn {
		t.Fatal("the refused on wired the registry")
	}
}

func TestDesktopWindowsOnOptionalModelAndArgRefusals(t *testing.T) {
	newDesktopFixture(t)
	ch, out := desktopChannels()
	if err := cmdDesktopStatus(ch); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "missing (run `kyacode codex-desktop on`") {
		t.Errorf("status on a bare home:\n%s", out.String())
	}
	if err := cmdDesktop([]string{"on", "  "}, ch); err == nil || !strings.Contains(err.Error(), "empty <model>") {
		t.Fatalf("a blank model was accepted: %v", err)
	}
	if err := cmdDesktop([]string{"open", "m1"}, ch); err == nil || !strings.Contains(err.Error(), "takes no model argument") {
		t.Fatalf("open with a model: %v", err)
	}
	out.Reset()
	if err := cmdDesktopOn("", ch); err != nil {
		t.Fatalf("on without a model: %v\n%s", err, out.String())
	}
	home, _ := shim.DesktopHomeDir()
	cfg := string(mustReadFile(t, filepath.Join(home, "config.toml")))
	if !strings.Contains(cfg, `model = "glm-5.3-flash"`) {
		t.Errorf("on without a model did not pin the first chat gateway model:\n%s", cfg)
	}
}

func TestDesktopWindowsOnWithoutModelReusesCurrentModelOrPicksDefault(t *testing.T) {
	newDesktopFixture(t)
	ch, _ := desktopChannels()
	if err := cmdDesktopOn("qwen3.8-27b", ch); err != nil {
		t.Fatal(err)
	}
	if err := cmdDesktopOn("", ch); err != nil {
		t.Fatalf("on without a model: %v", err)
	}
	home, _ := shim.DesktopHomeDir()
	cfg := string(mustReadFile(t, filepath.Join(home, "config.toml")))
	if !strings.Contains(cfg, `model = "qwen3.8-27b"`) {
		t.Errorf("on without a model did not keep the still-served model:\n%s", cfg)
	}
	// The current model disappears from the gateway: the first chat model
	// replaces it.
	gw2 := gatewaytest.Models(t, "sk-test-123456", []string{"glm-5.3-flash"})
	t.Setenv("KYA_GATEWAY", gw2.URL)
	if err := cmdDesktopOn("", ch); err != nil {
		t.Fatalf("on without a model on a changed gateway: %v", err)
	}
	cfg = string(mustReadFile(t, filepath.Join(home, "config.toml")))
	if !strings.Contains(cfg, `model = "glm-5.3-flash"`) || strings.Contains(cfg, "qwen3.8-27b") {
		t.Errorf("on without a model did not fall back to the first chat model:\n%s", cfg)
	}
}

func mustReadFile(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

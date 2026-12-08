package harness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"kyacode/internal/harness/sandbox"
	"kyacode/internal/shim"
)

// TestCodexGuiBuildWritesTheKeyFreeHome pins the persistent home's
// managed layer byte for byte: config.toml carries the full wiring pair
// set, the catalog renders from the stubbed harvest, the runtime record
// names an engine, and NO auth.json exists — the key-free-home doctrine
// the file comment records, enforced here so a credential file cannot
// creep back in.
func TestCodexGuiBuildWritesTheKeyFreeHome(t *testing.T) {
	withHome(t)
	stubCodexHarvest(t)
	stubCodexEngine(t)
	w := buildWire(t, codexGuiSpec, Endpoint{BaseURL: "https://127.0.0.1:1", Token: "sk-test-12345"}, "m1")
	if filepath.Base(w.Root) != shim.HomeName {
		t.Fatalf("home dir = %s, want the fixed name %q", w.Root, shim.HomeName)
	}
	cfg := string(mustRead(t, filepath.Join(w.Root, "config.toml")))
	for _, want := range []string{
		`model = "m1"`,
		`model_provider = "kya"`,
		`forced_login_method = "api"`,
		`web_search = "disabled"`,
		"features.daemon_auto_start = false",
		"features.plugins = false",
		`env_key = "KYA_API_KEY"`,
		`wire_api = "responses"`,
		// The catalog pin rides the pairs' %q rendering: backslashes are
		// escaped, so the TOML basic string stays parseable on Windows.
		`model_catalog_json = ` + strconv.Quote(filepath.Join(w.Root, "models.json")),
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config.toml missing %q:\n%s", want, cfg)
		}
	}
	if _, err := os.Stat(filepath.Join(w.Root, "auth.json")); !os.IsNotExist(err) {
		t.Errorf("the GUI home must hold NO auth.json (key rides the shim's env only); stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(w.Root, "models.json")); err != nil {
		t.Errorf("catalog models.json missing: %v", err)
	}
	rec := string(mustRead(t, filepath.Join(w.Root, "runtime.json")))
	if !strings.Contains(rec, `"codex_exe"`) {
		t.Errorf("runtime record missing codex_exe:\n%s", rec)
	}
}

// TestCodexGuiCarrierRefusesWhenTheLeaseIsHeld pins decision 1 (v1): a
// live server owns the home, so the launch refuses with the recovery
// instruction instead of rewriting config an app-server would never
// re-read.
func TestCodexGuiCarrierRefusesWhenTheLeaseIsHeld(t *testing.T) {
	withHome(t)
	home, err := shim.HomeDir()
	if err != nil {
		t.Fatalf("HomeDir: %v", err)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatalf("mkdir home: %v", err)
	}
	lease, err := sandbox.AcquireLease(home)
	if err != nil {
		t.Fatalf("acquire test lease: %v", err)
	}
	defer lease.Release()
	_, err = codexGuiSpec.CarrierBuild(Endpoint{BaseURL: "https://127.0.0.1:1", Token: "sk-test-12345"}, "m1", Catalog{})
	if err == nil {
		t.Fatal("CarrierBuild succeeded while the lease was held")
	}
	if !strings.Contains(err.Error(), "already live") {
		t.Errorf("refusal = %v, want the live-server recovery sentence", err)
	}
}

// TestCodexGuiAnnounceBlockAndShortLine pins the announce seam's two
// shapes: the state-change block (the one-time editor setup, including
// the WSL-off warning) and the quiet ready line.
func TestCodexGuiAnnounceBlockAndShortLine(t *testing.T) {
	home := filepath.Join("H", shim.HomeName)
	var got []byte
	orig := codexGuiWrite
	codexGuiWrite = func(b []byte) { got = append(got, b...) }
	t.Cleanup(func() { codexGuiWrite = orig })

	codexGuiAnnounce(home, "codex-cli 0.166.0", true)
	block := string(got)
	for _, want := range []string{"chatgpt.cliExecutable", "Run in WSL", "0.166.0", shim.HomeName} {
		if !strings.Contains(block, want) {
			t.Errorf("announce block missing %q:\n%s", want, block)
		}
	}
	got = nil
	codexGuiAnnounce(home, "codex-cli 0.166.0", false)
	if line := string(got); !strings.HasPrefix(line, "codex-gui: ready") {
		t.Errorf("ready line = %q, want the quiet codex-gui: ready form", line)
	}
}

// TestMatchCodexExtensionLines pins the exact-id matcher: the real id
// (bare and @version), and the refusal of similarly-named siblings
// (openai.codex-audio is a different extension; a prefix match here
// would install-gate on the wrong package).
func TestMatchCodexExtensionLines(t *testing.T) {
	listing := []byte("anthropic.claude-code@2.1.0\nopenai.codex-audio@26.1.0\nopenai.chatgpt@26.51021.22027\n")
	if !matchCodexExtensionLines(listing) {
		t.Error("the real extension id@version did not match")
	}
	if matchCodexExtensionLines([]byte("anthropic.claude-code\nopenai.codex-audio\n")) {
		t.Error("matched without the codex extension present")
	}
	if matchCodexExtensionLines([]byte("openai.chatgpt-extra@1.0.0\n")) {
		t.Error("a prefixed sibling matched — the id must match exactly, not by prefix")
	}
	if !matchCodexExtensionLines([]byte("OPENAI.CHATGPT@1.0.0\n")) {
		t.Error("case-insensitive id acceptance broke (editor listings vary)")
	}
}

// TestCodexGuiCleanupKeepsTheHome pins the lifecycle flip through the
// Wire: the launch's deferred cleanup must NOT reclaim the persistent
// home (its removal is the operator's, never a launch exit path's).
func TestCodexGuiCleanupKeepsTheHome(t *testing.T) {
	withHome(t)
	stubCodexHarvest(t)
	stubCodexEngine(t)
	w := buildWire(t, codexGuiSpec, Endpoint{BaseURL: "https://127.0.0.1:1", Token: "sk-test-12345"}, "m1")
	w.Cleanup()
	if _, err := os.Stat(w.Root); err != nil {
		t.Fatalf("persistent home gone after cleanup: %v", err)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

// TestPrepareCodexDesktopHomeHarvestsFromTheBundledEngine pins the macOS
// desktop home: its own codex-desktop dir; the catalog harvested from
// the EXACT engine passed in, under the lease (a second acquire during
// the harvest fails); a fresh catalog file published by config.toml's
// atomic replacement, the previous catalog kept and older ones gone;
// the engine recorded for the shim; no key; and the editor's codex-gui
// home and enable flag untouched. A held lease refuses the rewrite.
func TestPrepareCodexDesktopHomeHarvestsFromTheBundledEngine(t *testing.T) {
	withHome(t)
	var harvestedFrom []string
	var leaseFreeDuringHarvest []bool
	prev := codexCatalogEntryHarvestFrom
	codexCatalogEntryHarvestFrom = func(engine, home string) (map[string]any, bool) {
		harvestedFrom = append(harvestedFrom, engine)
		if l, err := sandbox.AcquireLease(home); err == nil {
			l.Release()
			leaseFreeDuringHarvest = append(leaseFreeDuringHarvest, true)
		} else {
			leaseFreeDuringHarvest = append(leaseFreeDuringHarvest, false)
		}
		return map[string]any{
			"slug": "harvested", "display_name": "Harvested", "visibility": "list", "priority": 1.0,
			"shell_type":     "unified_exec",
			"model_messages": map[string]any{"instructions_template": "You are the bundled engine's template."},
		}, true
	}
	t.Cleanup(func() { codexCatalogEntryHarvestFrom = prev })
	engine := filepath.Join(t.TempDir(), "ChatGPT.app", "codex")
	if err := os.MkdirAll(filepath.Dir(engine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(engine, []byte("engine"), 0o755); err != nil {
		t.Fatal(err)
	}
	ep := Endpoint{BaseURL: "https://127.0.0.1:1", Token: "sk-test-12345"}
	verified, err := shim.VerifiedEngine(engine, func(string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}

	catalogOf := func(home string) string {
		t.Helper()
		cfg := string(mustRead(t, filepath.Join(home, "config.toml")))
		for _, line := range strings.Split(cfg, "\n") {
			if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == "model_catalog_json" {
				p, err := strconv.Unquote(strings.TrimSpace(v))
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
		}
		t.Fatalf("config.toml names no catalog:\n%s", cfg)
		return ""
	}

	home, _, err := PrepareCodexDesktopHome(ep, "m1", engine, verified)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(home) != shim.DesktopHomeName {
		t.Fatalf("home = %s, want the %q dir", home, shim.DesktopHomeName)
	}
	if len(harvestedFrom) != 1 || harvestedFrom[0] != engine {
		t.Fatalf("harvested from %v, want exactly the bundled engine %s", harvestedFrom, engine)
	}
	if leaseFreeDuringHarvest[0] {
		t.Fatal("the lease was free during the rewrite")
	}
	first := catalogOf(home)
	if filepath.Dir(first) != home || !strings.HasPrefix(filepath.Base(first), "models-") {
		t.Fatalf("catalog %s is not a fresh file in the home", first)
	}
	catalog := string(mustRead(t, first))
	if !strings.Contains(catalog, "You are the bundled engine's template.") || !strings.Contains(catalog, `"m1"`) {
		t.Fatalf("catalog does not carry the harvested entry for m1:\n%s", catalog)
	}
	cfg := string(mustRead(t, filepath.Join(home, "config.toml")))
	if !strings.Contains(cfg, `model = "m1"`) || strings.Contains(cfg+catalog, "sk-test-12345") {
		t.Fatalf("config.toml:\n%s", cfg)
	}
	var rec struct{ Engine, Fingerprint string }
	if err := json.Unmarshal(mustRead(t, filepath.Join(home, "desktop-engine.json")), &rec); err != nil || rec.Engine != engine || rec.Fingerprint == "" {
		t.Fatalf("engine record = %+v, %v", rec, err)
	}

	// Two more rewrites: the newest and the previous catalog stay, the
	// first goes; a file kyacode did not publish stays; no temp file is
	// left.
	userFile := filepath.Join(home, "models-backup.json")
	if err := os.WriteFile(userFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PrepareCodexDesktopHome(ep, "m2", engine, verified); err != nil {
		t.Fatal(err)
	}
	second := catalogOf(home)
	if _, _, err := PrepareCodexDesktopHome(ep, "m3", engine, verified); err != nil {
		t.Fatal(err)
	}
	third := catalogOf(home)
	if second == first || third == second {
		t.Fatal("a rewrite reused the catalog file name")
	}
	for p, want := range map[string]bool{first: false, second: true, third: true, userFile: true} {
		if _, err := os.Stat(p); (err == nil) != want {
			t.Errorf("%s present=%v, want %v", filepath.Base(p), err == nil, want)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml.kyacode-new")); !os.IsNotExist(err) {
		t.Error("the staged config.toml was left behind")
	}

	editor, _ := shim.HomeDir()
	if _, err := os.Stat(editor); !os.IsNotExist(err) {
		t.Fatalf("the editor's codex-gui home was touched (%v)", err)
	}
	if p, _ := shim.EnableFlagPath(); func() bool { _, err := os.Stat(p); return err == nil }() {
		t.Fatal("the editor enable flag was set")
	}

	held, err := sandbox.AcquireLease(home)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	if _, _, err := PrepareCodexDesktopHome(ep, "m4", engine, verified); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("rewrite under a held lease: %v", err)
	}
	if strings.Contains(string(mustRead(t, filepath.Join(home, "config.toml"))), `"m4"`) {
		t.Fatal("the refused rewrite still changed config.toml")
	}
}

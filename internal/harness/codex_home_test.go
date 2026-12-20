package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kyacode/internal/shim"
)

func TestReadCodexHomeWiring(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	body := `# user comment
model = "m1"
model_catalog_json = "C:\\Users\\u\\.kyacode\\codex-desktop\\models.json"
model_provider = "kya"
model_reasoning_effort = "medium"

[model_providers.kya]
name = "KYA Gateway"
base_url = "https://gw.example/v1"

[desktop]
migratedFollowUpQueueToSteer = true
`
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := ReadCodexHomeWiring(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if w.BaseURL != "https://gw.example/v1" {
		t.Errorf("BaseURL = %q", w.BaseURL)
	}
	if w.Model != "m1" {
		t.Errorf("Model = %q", w.Model)
	}
	if w.Catalog != `C:\Users\u\.kyacode\codex-desktop\models.json` {
		t.Errorf("Catalog = %q", w.Catalog)
	}
	// A quoted table path reads the same as the bare dotted one.
	quoted := filepath.Join(dir, "quoted.toml")
	if err := os.WriteFile(quoted, []byte("[model_providers.\"kya\"]\nbase_url = 'https://single.example/v1'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if w, err := ReadCodexHomeWiring(quoted); err != nil || w.BaseURL != "https://single.example/v1" {
		t.Errorf("quoted table wiring = %+v, %v", w, err)
	}
	if _, err := ReadCodexHomeWiring(filepath.Join(dir, "missing.toml")); err == nil {
		t.Error("a missing config.toml produced no error")
	}
}

func TestReadCodexHomeWiringNormalizesKeysAndSkipsMultilineStrings(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct{ body, base, model, catalog string }{
		"quoted keys, header comment and multiline decoy": {
			body: `"model" = "m2"
"model_catalog_json" = 'C:\home\models.json'

[model_providers."kya"]  # gateway
"base_url" = "https://real.example/v1"  # production

[desktop]  # app
model = "not-the-root-model"
note = """
[model_providers.kya]
base_url = "https://fake.example/v1"
"""
`,
			base: "https://real.example/v1", model: "m2", catalog: `C:\home\models.json`,
		},
		"root dotted provider key": {
			body:  "model_providers.\"kya\".base_url = \"https://dotted.example/v1\"\n",
			base:  "https://dotted.example/v1",
			model: "", catalog: "",
		},
		"parent table dotted key": {
			body: "[model_providers]\nkya.base_url = \"https://parent.example/v1\"\n",
			base: "https://parent.example/v1",
		},
	}
	for name, tc := range cases {
		p := filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".toml")
		if err := os.WriteFile(p, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		w, err := ReadCodexHomeWiring(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if w.BaseURL != tc.base || w.Model != tc.model || w.Catalog != tc.catalog {
			t.Errorf("%s: wiring = %+v, want base=%q model=%q catalog=%q", name, w, tc.base, tc.model, tc.catalog)
		}
	}
}

func TestCodexConfigTomlMergedHandlesTOMLSpellings(t *testing.T) {
	existing := `"model" = "old"

[model_providers]
kya.base_url = "https://old.example/v1"
other = "keep"

[desktop]  # app
note = """
[model_providers.kya]
base_url = "https://inside-multiline.example/v1"
"""
`
	ep := Endpoint{BaseURL: "https://new.example", Token: "sk-test-12345"}
	pairs, err := codexWiringPairs(ep, "new-model", `C:\home\models.json`)
	if err != nil {
		t.Fatal(err)
	}
	got := codexConfigTomlMerged(pairs, []byte(existing))
	for _, want := range []string{
		`model = "new-model"`,
		`base_url = "https://new.example/v1"`,
		`other = "keep"`,
		`[desktop]  # app`,
		"note = \"\"\"\n[model_providers.kya]\nbase_url = \"https://inside-multiline.example/v1\"\n\"\"\"",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("merged config missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, `"old"`) || strings.Contains(got, "old.example") {
		t.Errorf("merged config kept superseded wiring:\n%s", got)
	}
	if n := strings.Count(got, `base_url = "https://new.example/v1"`); n != 1 {
		t.Errorf("managed base_url appears %d times:\n%s", n, got)
	}
	// A root dotted provider definition is superseded too.
	dotted := codexConfigTomlMerged(pairs, []byte("model_providers.\"kya\".base_url = \"https://old.example/v1\"\n"))
	if strings.Contains(dotted, "old.example") || strings.Count(dotted, `base_url = "https://new.example/v1"`) != 1 {
		t.Errorf("root dotted provider key survived:\n%s", dotted)
	}
	// A root inline features table is carried into [features] with the
	// managed keys inside it.
	inline := codexConfigTomlMerged(pairs, []byte("features = { daemon_auto_start = true, plugins = true, other = true }\n"))
	if strings.Contains(inline, "features = {") || strings.Contains(inline, "features.daemon_auto_start") {
		t.Errorf("inline features table was not rewritten:\n%s", inline)
	}
	featIdx := strings.Index(inline, "[features]")
	if featIdx < 0 || !strings.Contains(inline[featIdx:], "other = true") || !strings.Contains(inline[featIdx:], "daemon_auto_start = false") || !strings.Contains(inline[featIdx:], "plugins = false") {
		t.Errorf("inline features entries were not preserved under [features]:\n%s", inline)
	}
}

func TestCodexWiringPairsRejectsTOMLUnsafeControlChars(t *testing.T) {
	ep := Endpoint{BaseURL: "https://ok.example", Token: "sk-test-12345"}
	for _, model := range []string{"a\x07b", "a\x1bb", "a\x7fb"} {
		if _, err := codexWiringPairs(ep, model, ""); err == nil {
			t.Errorf("model %q was accepted into TOML", model)
		}
	}
	if _, err := codexWiringPairs(ep, "a\tb", ""); err != nil {
		t.Errorf("a tab is legal in a TOML basic string: %v", err)
	}
}

func TestCodexConfigTomlMergedKeepsAppSections(t *testing.T) {
	existing := `model = "old"
model_catalog_json = "/old/models.json"
model_provider = "kya"
forced_login_method = "api"
web_search = "disabled"
features.daemon_auto_start = false
features.plugins = false
model_reasoning_effort = "medium"

[model_providers.kya]
name = "Old Gateway"
base_url = "https://old.example/v1"
wire_api = "responses"
env_key = "KYA_API_KEY"

[desktop]
migratedFollowUpQueueToSteer = true

[mcp_servers.node_repl.env]
CODEX_CLI_PATH = 'C:\Users\u\.kyacode\shim\codex.exe'
CODEX_HOME = 'C:\Users\u\.codex'

[features]
daemon_auto_start = true
plugins = true
other = true
`
	ep := Endpoint{BaseURL: "https://new.example", Token: "sk-test-12345"}
	pairs, err := codexWiringPairs(ep, "new-model", `C:\home\models-abc.json`)
	if err != nil {
		t.Fatal(err)
	}
	got := codexConfigTomlMerged(pairs, []byte(existing))
	for _, want := range []string{
		`model = "new-model"`,
		`base_url = "https://new.example/v1"`,
		`name = "KYA Gateway"`,
		`model_reasoning_effort = "medium"`,
		"[desktop]",
		"migratedFollowUpQueueToSteer = true",
		"[mcp_servers.node_repl.env]",
		`CODEX_CLI_PATH = 'C:\Users\u\.kyacode\shim\codex.exe'`,
		`CODEX_HOME = 'C:\Users\u\.codex'`,
		"[features]",
		"other = true",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("merged config missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "daemon_auto_start = true") || strings.Contains(got, "plugins = true") {
		t.Errorf("merged config kept superseded [features] keys:\n%s", got)
	}
	// The managed feature keys moved into the preserved [features] table
	// rather than staying as root dotted keys (which would declare the
	// same table twice).
	if strings.Contains(got, "features.daemon_auto_start") || strings.Contains(got, "features.plugins") {
		t.Errorf("managed features keys stayed as root dotted keys beside [features]:\n%s", got)
	}
	featIdx := strings.Index(got, "[features]")
	if featIdx < 0 || !strings.Contains(got[featIdx:], "daemon_auto_start = false") || !strings.Contains(got[featIdx:], "plugins = false") {
		t.Errorf("managed features keys not inside [features]:\n%s", got)
	}
	for _, bad := range []string{
		`"old"`, "old.example", "/old/models.json", "Old Gateway",
	} {
		if strings.Contains(got, bad) {
			t.Errorf("merged config kept superseded wiring %q:\n%s", bad, got)
		}
	}
	if n := strings.Count(got, "[model_providers.kya]"); n != 1 {
		t.Errorf("[model_providers.kya] appears %d times:\n%s", n, got)
	}
	if n := strings.Count(got, "model = "); n != 1 {
		t.Errorf("root model key appears %d times:\n%s", n, got)
	}
	if strings.Index(got, `model_reasoning_effort = "medium"`) > strings.Index(got, "[model_providers.kya]") {
		t.Errorf("a preserved root key landed after the provider table:\n%s", got)
	}
	if strings.Index(got, "[desktop]") < strings.Index(got, "[model_providers.kya]") {
		t.Errorf("a preserved app table landed before the provider table:\n%s", got)
	}
}

func TestCodexConfigTomlMergedWithoutExtrasIsByteIdentical(t *testing.T) {
	ep := Endpoint{BaseURL: "https://new.example", Token: "sk-test-12345"}
	pairs, err := codexWiringPairs(ep, "m1", `C:\home\models.json`)
	if err != nil {
		t.Fatal(err)
	}
	want := codexConfigToml(pairs)
	for name, existing := range map[string][]byte{
		"empty":        nil,
		"managed only": []byte(want),
	} {
		if got := codexConfigTomlMerged(pairs, existing); got != want {
			t.Errorf("%s: merged output differs from the managed rendering\n got:\n%s\nwant:\n%s", name, got, want)
		}
	}
}

func TestWriteCodexGuiHomePreservesAppSections(t *testing.T) {
	withHome(t)
	home, err := shim.DesktopHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	old := `model = "old"
model_provider = "kya"

[model_providers.kya]
name = "Old Gateway"
base_url = "https://old.example/v1"

[desktop]
migratedFollowUpQueueToSteer = true

[plugins."documents@openai-primary-runtime"]
enabled = true
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := codexCatalogEntryHarvestFrom
	codexCatalogEntryHarvestFrom = func(string, string) (map[string]any, bool) { return nil, false }
	t.Cleanup(func() { codexCatalogEntryHarvestFrom = prev })
	engine := filepath.Join(t.TempDir(), "codex.exe")
	if err := os.WriteFile(engine, []byte("engine"), 0o700); err != nil {
		t.Fatal(err)
	}
	ep := Endpoint{BaseURL: "https://new.example", Token: "sk-test-12345"}
	cat := Catalog{ids: []string{"m1"}, pin: "m1"}
	if _, _, err := writeCodexGuiHome(shim.DesktopHomeName, ep, "m1", cat, engine, true); err != nil {
		t.Fatal(err)
	}
	body := string(mustRead(t, filepath.Join(home, "config.toml")))
	for _, want := range []string{`model = "m1"`, `base_url = "https://new.example/v1"`, "[desktop]", "migratedFollowUpQueueToSteer = true", `[plugins."documents@openai-primary-runtime"]`} {
		if !strings.Contains(body, want) {
			t.Errorf("rewritten home config missing %q:\n%s", want, body)
		}
	}
	for _, bad := range []string{`"old"`, "old.example", "Old Gateway"} {
		if strings.Contains(body, bad) {
			t.Errorf("rewritten home config kept %q:\n%s", bad, body)
		}
	}
	// A second rewrite must not duplicate managed keys or tables.
	if _, _, err := writeCodexGuiHome(shim.DesktopHomeName, ep, "m2", cat, engine, true); err != nil {
		t.Fatal(err)
	}
	body = string(mustRead(t, filepath.Join(home, "config.toml")))
	if n := strings.Count(body, "[model_providers.kya]"); n != 1 {
		t.Errorf("[model_providers.kya] appears %d times after rewrite:\n%s", n, body)
	}
	if n := strings.Count(body, "model = "); n != 1 {
		t.Errorf("root model key appears %d times after rewrite:\n%s", n, body)
	}
}

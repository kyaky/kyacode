package claude3p

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"kyacode/internal/harness/sandbox"
	"kyacode/internal/rootdir"
)

var uuidShape = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)

func withTempRoot(t *testing.T) string {
	t.Helper()
	setPlatform(t, "windows")
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("HOME", local) // the ownership record lives under ~/.kyacode
	t.Setenv("USERPROFILE", local)
	return filepath.Join(local, "Claude-3p", "configLibrary")
}

// setPlatform pins the layout under test (production follows
// runtime.GOOS; the CI runners are Linux and Windows).
func setPlatform(t *testing.T, goos string) {
	t.Helper()
	prev := platform
	platform = goos
	t.Cleanup(func() { platform = prev })
}

// TestUUIDv4Shape pins the identifier grammar the app's loader regex
// demands (36 chars, version-4 bits).
func TestUUIDv4Shape(t *testing.T) {
	id, err := uuidv4()
	if err != nil {
		t.Fatal(err)
	}
	if !uuidShape.MatchString(id) {
		t.Fatalf("uuid %q does not match the v4 shape", id)
	}
	id2, _ := uuidv4()
	if id2 == id {
		t.Fatal("two uuid calls produced the same id")
	}
}

// TestBuildPinsTheHelperWiring pins the flat v1 body byte-for-byte at
// the key level: gateway provider, bearer, the credential helper pointing
// at kyacode itself (NO api-key field - the credential never rests in
// the config), the model entries with behavesAs and the lifted effort
// cap, and the chat-tab keep-alive.
func TestBuildPinsTheHelperWiring(t *testing.T) {
	setPlatform(t, "windows")
	metaBody, id, cfgBody, err := Build(
		[]Model{{Name: "glm-5.3-flash"}, {Name: "qwen3.8-27b"}},
		"https://inf.kyaky.ai", `C:\Programs\kyacode\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	if !uuidShape.MatchString(id) {
		t.Fatalf("build id %q is not a v4 uuid", id)
	}
	var cfg map[string]any
	if err := json.Unmarshal(cfgBody, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["inferenceProvider"] != "gateway" {
		t.Errorf("inferenceProvider = %v", cfg["inferenceProvider"])
	}
	if cfg["inferenceGatewayBaseUrl"] != "https://inf.kyaky.ai" {
		t.Errorf("base url = %v (want the /v1-less canonical base)", cfg["inferenceGatewayBaseUrl"])
	}
	if cfg["inferenceGatewayAuthScheme"] != "bearer" {
		t.Errorf("auth scheme = %v", cfg["inferenceGatewayAuthScheme"])
	}
	if cfg["inferenceCredentialKind"] != "helper-script" {
		t.Errorf("credential kind = %v", cfg["inferenceCredentialKind"])
	}
	if _, has := cfg["inferenceGatewayApiKey"]; has {
		t.Error("the config carries an api-key field - the credential must ride the helper only")
	}
	if cfg["inferenceCredentialHelperWindows"] != `C:\Programs\kyacode\kyacode.exe` {
		t.Errorf("helper path = %v", cfg["inferenceCredentialHelperWindows"])
	}
	if _, has := cfg["inferenceCredentialHelper"]; has {
		t.Error("the Windows body grew the macOS helper key - it must stay byte-identical to the verified one")
	}
	args, _ := cfg["inferenceCredentialHelperArgs"].([]any)
	if len(args) != 1 || args[0] != "claude-desktop-cred" {
		t.Errorf("helper args = %v, want [claude-desktop-cred]", args)
	}
	models, _ := cfg["inferenceModels"].([]any)
	if len(models) != 2 {
		t.Fatalf("models = %v, want two entries", models)
	}
	first := models[0].(map[string]any)
	if first["name"] != "glm-5.3-flash" || first["behavesAs"] != "claude-sonnet-5" || first["maxEffort"] != "high" {
		t.Errorf("first model entry = %v", first)
	}
	if _, has := first["labelOverride"]; has {
		t.Errorf("an unlabelled row must carry no labelOverride, got %v", first)
	}
	if cfg["chatTabEnabled"] != true {
		t.Error("chatTabEnabled must keep the Chat tab alive in 3P mode")
	}
	var m meta
	if err := json.Unmarshal(metaBody, &m); err != nil {
		t.Fatal(err)
	}
	if m.AppliedID != id || len(m.Entries) != 1 || m.Entries[0].ID != id || m.Entries[0].Name != entryName {
		t.Fatalf("meta = %+v, want the applied id wired to the kyacode entry", m)
	}
	// BOM-less: the app's JSON parse is reported to choke on a BOM.
	if strings.HasPrefix(string(cfgBody), "\xef\xbb\xbf") {
		t.Error("config body carries a BOM")
	}
}

// TestBuildLabelsAliasRows pins the alias row shape: the alias is the
// wire name (the one the app's name check judges) and the real model
// behind it rides labelOverride, the app's "Display name". A label equal
// to the name is redundant and omitted; blank names are skipped.
func TestBuildLabelsAliasRows(t *testing.T) {
	setPlatform(t, "windows")
	_, _, cfgBody, err := Build([]Model{
		{Name: "anthropic/claude-rts-5.3-flash", Label: "glm-5.3-flash"},
		{Name: "claude-sonnet-5", Label: "claude-sonnet-5"},
		{Name: "  ", Label: "ghost"},
	}, "https://g.example", `C:\k\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		InferenceModels []map[string]any `json:"inferenceModels"`
	}
	if err := json.Unmarshal(cfgBody, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.InferenceModels) != 2 {
		t.Fatalf("inferenceModels = %v, want the two non-blank rows", cfg.InferenceModels)
	}
	alias := cfg.InferenceModels[0]
	if alias["name"] != "anthropic/claude-rts-5.3-flash" || alias["labelOverride"] != "glm-5.3-flash" {
		t.Errorf("alias row = %v, want the alias as name and the served model as labelOverride", alias)
	}
	if alias["behavesAs"] != "claude-sonnet-5" || alias["maxEffort"] != "high" {
		t.Errorf("alias row = %v, want the same behavesAs/maxEffort as any row", alias)
	}
	if _, has := cfg.InferenceModels[1]["labelOverride"]; has {
		t.Errorf("a label equal to the name must be omitted, got %v", cfg.InferenceModels[1])
	}
}

// TestApplyRemoveOwnershipLifecycle walks the ownership doctrine end to
// end on a temp root: apply over absent, re-apply without orphans,
// foreign-refusal on apply and remove, and the unapplied-entry removal
// that preserves the foreign configuration.
func TestApplyRemoveOwnershipLifecycle(t *testing.T) {
	dir := withTempRoot(t)

	id, err := Apply([]Model{{Name: "m1"}}, "https://g.example", "C:\\k\\kyacode.exe")
	if err != nil {
		t.Fatalf("apply over absent: %v", err)
	}
	state, applied, err := ReadState()
	if err != nil || state != StateOurs || applied != id {
		t.Fatalf("state after apply = %v/%q/%v, want ours/%s", state, applied, err, id)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json")); err != nil {
		t.Fatalf("entry file missing: %v", err)
	}

	// Re-apply: a fresh id, the old entry file gone.
	id2, err := Apply([]Model{{Name: "m1"}, {Name: "m2"}}, "https://g.example", "C:\\k\\kyacode.exe")
	if err != nil {
		t.Fatalf("re-apply: %v", err)
	}
	if id2 == id {
		t.Fatal("re-apply reused the id")
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json")); !os.IsNotExist(err) {
		t.Fatalf("the previous entry file survived re-apply: %v", err)
	}

	// A foreign configuration takes over (the in-app window's write):
	// apply must refuse, and remove removes only our entry while the
	// foreign configuration survives.
	foreignID := "00000000-0000-4000-8000-0000000000aa"
	if err := os.WriteFile(filepath.Join(dir, foreignID+".json"), []byte(`{"inferenceProvider":"gateway"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fm := meta{AppliedID: foreignID, Entries: []metaEntry{
		{ID: id2, Name: entryName},
		{ID: foreignID, Name: "user's own"},
	}}
	body, err := json.MarshalIndent(fm, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "_meta.json"), append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", "C:\\k\\kyacode.exe"); err == nil || !strings.Contains(err.Error(), "not kyacode's") {
		t.Fatalf("apply over foreign = %v, want the foreign refusal", err)
	}
	if _, err := Remove(); err != nil {
		t.Fatalf("remove with our unapplied entry: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, id2+".json")); !os.IsNotExist(err) {
		t.Fatal("our entry file survived remove")
	}
	state, applied, err = ReadState()
	if err != nil || state != StateForeign || applied != foreignID {
		t.Fatalf("state after remove = %v/%q/%v, want foreign/%s", state, applied, err, foreignID)
	}

	// Remove with nothing of ours: loud refusal.
	if _, err := Remove(); err == nil {
		t.Fatal("remove with a foreign-only library succeeded")
	}

	// Off from ours: both files gone, the app returns to first-party.
	// The library still holds the foreign configuration from the step
	// above, so the reset deletes _meta.json first - the refusal the
	// previous Apply hit is the correct product behavior, not a bug.
	if err := os.Remove(filepath.Join(dir, "_meta.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", "C:\\k\\kyacode.exe"); err != nil {
		t.Fatal(err)
	}
	if after, err := Remove(); err != nil || after != StateAbsent {
		t.Fatalf("remove from ours: %v, %v", after, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "_meta.json")); !os.IsNotExist(err) {
		t.Fatal("_meta.json survived a full remove")
	}
}

// TestBuildUsesTheMacHelperKey pins the macOS body: the helper rides the
// schema's base key inferenceCredentialHelper (the one the app reads on
// darwin), and the win32 variant - whose schema demands a drive-letter
// path - is absent, so a POSIX path can never fail that validation.
func TestBuildUsesTheMacHelperKey(t *testing.T) {
	setPlatform(t, "darwin")
	_, _, cfgBody, err := Build([]Model{{Name: "anthropic/claude-x", Label: "glm-5.3-flash"}},
		"https://inf.kyaky.ai", "/Users/u/.local/bin/kyacode")
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(cfgBody, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["inferenceCredentialHelper"] != "/Users/u/.local/bin/kyacode" {
		t.Errorf("inferenceCredentialHelper = %v", cfg["inferenceCredentialHelper"])
	}
	if _, has := cfg["inferenceCredentialHelperWindows"]; has {
		t.Error("the macOS body carries the win32 helper variant")
	}
	args, _ := cfg["inferenceCredentialHelperArgs"].([]any)
	if len(args) != 1 || args[0] != "claude-desktop-cred" {
		t.Errorf("helper args = %v", args)
	}
}

// TestDirFollowsThePlatform pins the roots the app itself computes:
// LOCALAPPDATA on Windows, Application Support under HOME on macOS, and
// a plain refusal elsewhere.
func TestDirFollowsThePlatform(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on a Windows runner
	setPlatform(t, "darwin")
	d, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "Library", "Application Support", "Claude-3p"); d != want {
		t.Errorf("darwin Dir = %q, want %q", d, want)
	}
	setPlatform(t, "linux")
	t.Setenv("XDG_CONFIG_HOME", "")
	if d, err := Dir(); err != nil || d != filepath.Join(home, ".config", "Claude-3p") {
		t.Errorf("linux Dir = %q, %v", d, err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg"))
	if d, err := Dir(); err != nil || d != filepath.Join(home, "xdg", "Claude-3p") {
		t.Errorf("linux XDG Dir = %q, %v", d, err)
	}
	setPlatform(t, "plan9")
	if _, err := Dir(); err == nil {
		t.Error("an unsupported platform must be refused")
	}
	setPlatform(t, "windows")
	t.Setenv("LOCALAPPDATA", "")
	if _, err := Dir(); err == nil {
		t.Error("windows Dir without LOCALAPPDATA must fail")
	}
}

// TestDeploymentModeReadsTheChooser pins the read of the app's own
// chooser file: absent file and absent key read as "", a "1p" choice is
// reported, and the file is never written.
func TestDeploymentModeReadsTheChooser(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // os.UserHomeDir on a Windows runner
	setPlatform(t, "darwin")
	if m, err := DeploymentMode(); err != nil || m != "" {
		t.Fatalf("absent file: %q, %v", m, err)
	}
	root := filepath.Join(home, "Library", "Application Support", "Claude-3p")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(root, "claude_desktop_config.json")
	write := func(body string) {
		if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"enterpriseConfig":{},"_cfprefsMigrated":true}`)
	if m, err := DeploymentMode(); err != nil || m != "" {
		t.Fatalf("no key: %q, %v", m, err)
	}
	write(`{"deploymentMode":"1p"}`)
	if m, err := DeploymentMode(); err != nil || m != "1p" {
		t.Fatalf("1p: %q, %v", m, err)
	}
}

// TestManagedPrefsOnlyOnMac pins the MDM probe: the machine and per-user
// plists are reported on darwin, nothing elsewhere.
func TestManagedPrefsOnlyOnMac(t *testing.T) {
	root := t.TempDir()
	prev := ManagedPrefsRoot
	ManagedPrefsRoot = root
	t.Cleanup(func() { ManagedPrefsRoot = prev })
	t.Setenv("USER", "u")
	setPlatform(t, "darwin")
	if got := ManagedPrefs(); len(got) != 0 {
		t.Fatalf("empty root reported %v", got)
	}
	if err := os.MkdirAll(filepath.Join(root, "u"), 0o755); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(root, "u", "com.anthropic.claudefordesktop.plist")
	if err := os.WriteFile(user, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := ManagedPrefs(); len(got) != 1 || got[0] != user {
		t.Fatalf("got %v, want [%s]", got, user)
	}
	setPlatform(t, "windows")
	if got := ManagedPrefs(); len(got) != 0 {
		t.Fatalf("windows reported %v", got)
	}
}

// TestMetaEditsKeepWhatTheAppOwns pins the round-trip doctrine: re-on
// replaces only our entry (another, unapplied entry and unknown keys
// survive); a hybridPointer is a takeover that on refuses and status
// reports; off removes only our entry and file and keeps the pointer.
func TestMetaEditsKeepWhatTheAppOwns(t *testing.T) {
	dir := withTempRoot(t)
	id, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	metaFile := filepath.Join(dir, "_meta.json")
	read := func() map[string]any {
		t.Helper()
		b, err := os.ReadFile(metaFile)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	write := func(m map[string]any) {
		t.Helper()
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(metaFile, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	userID := "00000000-0000-4000-8000-0000000000bb"
	m := read()
	m["entries"] = append(m["entries"].([]any), map[string]any{"id": userID, "name": "Default", "extra": 7.0})
	m["futureKey"] = "kept"
	write(m)

	id2, err := Apply([]Model{{Name: "m2"}}, "https://g.example", `C:\k\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	m = read()
	if m["appliedId"] != id2 || m["futureKey"] != "kept" {
		t.Fatalf("re-on meta = %v", m)
	}
	entries := m["entries"].([]any)
	if len(entries) != 2 {
		t.Fatalf("entries = %v, want the user's entry and our new one", entries)
	}
	var sawUser bool
	for _, e := range entries {
		em := e.(map[string]any)
		if em["id"] == id {
			t.Fatal("our previous entry stayed in the index")
		}
		if em["id"] == userID {
			sawUser = em["extra"] == 7.0
		}
	}
	if !sawUser {
		t.Fatalf("the user's entry lost a field: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json")); !os.IsNotExist(err) {
		t.Fatal("our previous entry file survived re-on")
	}

	// A pointer without bootstrapUrl is not one the app follows.
	m["hybridPointer"] = map[string]any{"url": "https://bootstrap.example"}
	write(m)
	if st, _, err := ReadState(); err != nil || st != StateOurs {
		t.Fatalf("state with a url-less pointer = %v, %v", st, err)
	}
	m["hybridPointer"] = map[string]any{"bootstrapUrl": "https://bootstrap.example"}
	write(m)
	if st, _, err := ReadState(); err != nil || st != StateHybrid {
		t.Fatalf("state with a hybrid pointer = %v, %v", st, err)
	}
	if _, err := Apply([]Model{{Name: "m3"}}, "https://g.example", `C:\k\kyacode.exe`); err == nil {
		t.Fatal("on over a hybrid pointer succeeded")
	}
	if after, err := Remove(); err != nil || after != StateHybrid {
		t.Fatalf("off under a pointer: %v, %v", after, err)
	}
	m = read()
	if m["hybridPointer"] == nil || m["futureKey"] != "kept" || m["appliedId"] != userID {
		t.Fatalf("off meta = %v, want the pointer and keys kept and appliedId on the user's entry", m)
	}
	if len(m["entries"].([]any)) != 1 {
		t.Fatalf("off entries = %v", m["entries"])
	}
	if _, err := os.Stat(filepath.Join(dir, id2+".json")); !os.IsNotExist(err) {
		t.Fatal("our entry file survived off")
	}

	// Only our entry plus another key: off keeps the file, drops appliedId.
	if err := os.Remove(metaFile); err != nil {
		t.Fatal(err)
	}
	id3, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	m = read()
	m["futureKey"] = "kept"
	write(m)
	if after, err := Remove(); err != nil || after != StateAbsent {
		t.Fatalf("off with a foreign key: %v, %v", after, err)
	}
	m = read()
	if _, has := m["appliedId"]; has || m["futureKey"] != "kept" {
		t.Fatalf("off with a foreign key = %v", m)
	}
	_ = id3
	// on -> off -> on: an index with no applied entry runs nothing, so
	// on applies again.
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); err != nil {
		t.Fatalf("on after off with a kept key: %v", err)
	}
}

// TestOwnershipFollowsTheRecordNotTheName pins the copy case: the app
// lets a user copy or rename a configuration to "kyacode gateway", and
// that copy (its index entry and its file) survives on and off. A
// legacy library (no record) with two such entries is refused rather
// than guessed.
func TestOwnershipFollowsTheRecordNotTheName(t *testing.T) {
	dir := withTempRoot(t)
	id, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	copyID := "00000000-0000-4000-8000-0000000000cc"
	copyBody := []byte(`{"inferenceProvider":"gateway","note":"the user's copy"}`)
	if err := os.WriteFile(filepath.Join(dir, copyID+".json"), copyBody, 0o600); err != nil {
		t.Fatal(err)
	}
	metaFile := filepath.Join(dir, "_meta.json")
	var m map[string]any
	b, _ := os.ReadFile(metaFile)
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	m["entries"] = append(m["entries"].([]any), map[string]any{"id": copyID, "name": entryName})
	b, _ = json.Marshal(m)
	if err := os.WriteFile(metaFile, b, 0o600); err != nil {
		t.Fatal(err)
	}
	keepsCopy := func(stage string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(dir, copyID+".json"))
		if err != nil || string(got) != string(copyBody) {
			t.Fatalf("%s: the copy's file = %q, %v", stage, got, err)
		}
		b, _ := os.ReadFile(metaFile)
		if !strings.Contains(string(b), copyID) {
			t.Fatalf("%s: the copy left the index:\n%s", stage, b)
		}
	}
	id2, err := Apply([]Model{{Name: "m2"}}, "https://g.example", `C:\k\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	keepsCopy("re-on")
	if strings.Contains(func() string { b, _ := os.ReadFile(metaFile); return string(b) }(), id) {
		t.Fatal("our previous entry stayed")
	}
	if after, err := Remove(); err != nil || after != StateForeign {
		t.Fatalf("off: %v, %v (want the copy applied next)", after, err)
	}
	keepsCopy("off")
	if _, err := os.Stat(filepath.Join(dir, id2+".json")); !os.IsNotExist(err) {
		t.Fatal("our file survived off")
	}

	// Legacy: no record, two entries with kyacode's name.
	rec, _ := ownedPath()
	if err := os.Remove(rec); err != nil {
		t.Fatal(err)
	}
	wired := []byte(`{"inferenceCredentialHelperArgs":["claude-desktop-cred"]}`)
	a, b2 := "00000000-0000-4000-8000-0000000000dd", "00000000-0000-4000-8000-0000000000de"
	for _, id := range []string{a, b2} {
		if err := os.WriteFile(filepath.Join(dir, id+".json"), wired, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m = map[string]any{"appliedId": a, "entries": []any{
		map[string]any{"id": copyID, "name": entryName},
		map[string]any{"id": a, "name": entryName, "provider": "gateway"},
		map[string]any{"id": b2, "name": entryName, "provider": "gateway"},
	}}
	b, _ = json.Marshal(m)
	if err := os.WriteFile(metaFile, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("legacy ambiguous on: %v", err)
	}
	if _, err := Remove(); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("legacy ambiguous off: %v", err)
	}
	keepsCopy("ambiguous")
}

// TestApplyAbortsOnAConcurrentIndexChange pins the optimistic check: an
// index the app saved between kyacode's read and its publish is never
// overwritten, and the half-made entry file is cleaned up.
func TestApplyAbortsOnAConcurrentIndexChange(t *testing.T) {
	dir := withTempRoot(t)
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); err != nil {
		t.Fatal(err)
	}
	metaFile := filepath.Join(dir, "_meta.json")
	saved := []byte(`{"appliedId":"x","entries":[{"id":"00000000-0000-4000-8000-0000000000ee","name":"Default"}],"saved":"by the app"}`)
	prev := beforePublish
	beforePublish = func() { _ = os.WriteFile(metaFile, saved, 0o600) }
	t.Cleanup(func() { beforePublish = prev })
	before, _ := os.ReadDir(dir)
	if _, err := Apply([]Model{{Name: "m2"}}, "https://g.example", `C:\k\kyacode.exe`); !errors.Is(err, ErrChanged) {
		t.Fatalf("apply over a concurrent change: %v", err)
	}
	if got, _ := os.ReadFile(metaFile); string(got) != string(saved) {
		t.Fatalf("the app's index was overwritten:\n%s", got)
	}
	after, _ := os.ReadDir(dir)
	if len(after) != len(before) {
		t.Fatalf("files before %d, after %d (a half-made entry or temp file stayed)", len(before), len(after))
	}
}

// TestAppliedFileWithoutAnEntryIsInCharge pins the loader rule: the app
// reads <appliedId>.json whether or not an index entry lists it, so such
// an id is a foreign configuration in charge (on refuses), and an
// appliedId whose file is missing runs nothing (on applies).
func TestAppliedFileWithoutAnEntryIsInCharge(t *testing.T) {
	dir := withTempRoot(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	live := "00000000-0000-4000-8000-0000000000ab"
	meta := `{"appliedId":"` + live + `","entries":[]}`
	if err := os.WriteFile(filepath.Join(dir, "_meta.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _, err := ReadState(); err != nil || st != StateAbsent {
		t.Fatalf("missing file: %v %v", st, err)
	}
	if err := os.WriteFile(filepath.Join(dir, live+".json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, _, err := ReadState(); err != nil || st != StateForeign {
		t.Fatalf("live unlisted file: %v %v", st, err)
	}
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); !errors.Is(err, ErrForeign) {
		t.Fatalf("on over a live unlisted configuration: %v", err)
	}
}

// TestLegacyMigrationSurvivesAFailedPublish pins the v0.3.x upgrade: a
// library with no ownership record whose first re-on loses the publish
// race keeps its claim (the record is restored to absent), so a retry
// and an off both still work.
func TestLegacyMigrationSurvivesAFailedPublish(t *testing.T) {
	dir := withTempRoot(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := "00000000-0000-4000-8000-0000000000ac"
	if err := os.WriteFile(filepath.Join(dir, legacy+".json"), []byte(`{"inferenceCredentialHelperArgs":["claude-desktop-cred"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := `{"appliedId":"` + legacy + `","entries":[{"id":"` + legacy + `","name":"` + entryName + `","provider":"gateway"}]}`
	metaFile := filepath.Join(dir, "_meta.json")
	if err := os.WriteFile(metaFile, []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := beforePublish
	beforePublish = func() {
		// The app re-saves the same content: the bytes differ (spacing),
		// so the publish aborts.
		_ = os.WriteFile(metaFile, []byte(meta+"\n"), 0o600)
	}
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); !errors.Is(err, ErrChanged) {
		t.Fatalf("first re-on: %v", err)
	}
	beforePublish = prev
	if rec, _ := ownedPath(); fileExistsT(rec) {
		t.Fatal("a failed legacy migration left an ownership record behind")
	}
	if st, _, err := ReadState(); err != nil || st != StateOurs {
		t.Fatalf("after the failed migration: %v %v", st, err)
	}
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, legacy+".json")); !os.IsNotExist(err) {
		t.Fatal("the migrated legacy entry file survived")
	}
	if _, err := Remove(); err != nil {
		t.Fatalf("off after migration: %v", err)
	}
}

// TestLegacyRenamedOriginalKeepsTheUsersCopy pins the v0.3.x cases the
// app's copy makes possible. kyacode's v0.3 entry is the only one with
// provider "gateway" (the app's copy writes {id, name}; its rename keeps
// the rest), so without a record a copy is never claimed, whatever it is
// named: with the original renamed, or deleted, a copy named "kyacode
// gateway" (same helper wiring) is left alone by off and on - its file
// byte-identical. Two entries with all three marks are ambiguous.
func TestLegacyRenamedOriginalKeepsTheUsersCopy(t *testing.T) {
	dir := withTempRoot(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	wired := []byte(`{"inferenceProvider":"gateway","inferenceCredentialHelperArgs":["claude-desktop-cred"],"inferenceModels":[{"name":"x"}]}`)
	orig, copyID := "00000000-0000-4000-8000-0000000000ad", "00000000-0000-4000-8000-0000000000ae"
	for _, id := range []string{orig, copyID} {
		if err := os.WriteFile(filepath.Join(dir, id+".json"), wired, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeMeta := func(meta string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "_meta.json"), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	intact := func(stage string, ids ...string) {
		t.Helper()
		for _, id := range ids {
			if got, err := os.ReadFile(filepath.Join(dir, id+".json")); err != nil || string(got) != string(wired) {
				t.Fatalf("%s: %s = %q, %v", stage, id, got, err)
			}
		}
	}
	// Original renamed, copy named "kyacode gateway" and applied.
	writeMeta(`{"appliedId":"` + copyID + `","entries":[{"id":"` + orig + `","name":"my renamed original","provider":"gateway"},{"id":"` + copyID + `","name":"` + entryName + `"}]}`)
	if _, err := Remove(); err == nil {
		t.Fatal("off claimed the copy (or the renamed original)")
	}
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); !errors.Is(err, ErrForeign) {
		t.Fatalf("on over the applied copy: %v", err)
	}
	intact("renamed original", orig, copyID)

	// Original deleted in the app: only the copy remains.
	if err := os.Remove(filepath.Join(dir, orig+".json")); err != nil {
		t.Fatal(err)
	}
	writeMeta(`{"appliedId":"` + copyID + `","entries":[{"id":"` + copyID + `","name":"` + entryName + `"}]}`)
	if _, err := Remove(); err == nil {
		t.Fatal("off claimed the only remaining copy")
	}
	intact("original deleted", copyID)

	// Two entries with all three marks: ambiguous, nothing touched.
	if err := os.WriteFile(filepath.Join(dir, orig+".json"), wired, 0o600); err != nil {
		t.Fatal(err)
	}
	writeMeta(`{"appliedId":"` + orig + `","entries":[{"id":"` + orig + `","name":"` + entryName + `","provider":"gateway"},{"id":"` + copyID + `","name":"` + entryName + `","provider":"gateway"}]}`)
	if _, err := Remove(); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("two marked entries: %v", err)
	}
	intact("ambiguous", orig, copyID)

	// An unreadable candidate file is an error, never a guess.
	if runtime.GOOS != "windows" {
		writeMeta(`{"appliedId":"` + orig + `","entries":[{"id":"` + orig + `","name":"` + entryName + `","provider":"gateway"}]}`)
		if err := os.Chmod(filepath.Join(dir, orig+".json"), 0); err != nil {
			t.Fatal(err)
		}
		_, err := Remove()
		os.Chmod(filepath.Join(dir, orig+".json"), 0o600)
		if err == nil || !strings.Contains(err.Error(), "establish ownership") {
			t.Fatalf("unreadable candidate: %v", err)
		}
		intact("unreadable", orig)
	}
}

// TestEditsRefuseWhileAnotherKyacodeHoldsTheLock pins the cross-process
// lock at both entry points: with claude-desktop.lock held, on and off
// refuse and change neither the index nor the ownership record.
func TestEditsRefuseWhileAnotherKyacodeHoldsTheLock(t *testing.T) {
	dir := withTempRoot(t)
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); err != nil {
		t.Fatal(err)
	}
	root, _ := rootdir.Path()
	held, err := sandbox.LockFile(filepath.Join(root, "claude-desktop.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer held.Release()
	rec, _ := ownedPath()
	metaBefore, _ := os.ReadFile(filepath.Join(dir, "_meta.json"))
	recBefore, _ := os.ReadFile(rec)
	if _, err := Apply([]Model{{Name: "m2"}}, "https://g.example", `C:\k\kyacode.exe`); err == nil || !strings.Contains(err.Error(), "another kyacode") {
		t.Fatalf("on under a held lock: %v", err)
	}
	if _, err := Remove(); err == nil || !strings.Contains(err.Error(), "another kyacode") {
		t.Fatalf("off under a held lock: %v", err)
	}
	metaAfter, _ := os.ReadFile(filepath.Join(dir, "_meta.json"))
	recAfter, _ := os.ReadFile(rec)
	if string(metaBefore) != string(metaAfter) || string(recBefore) != string(recAfter) {
		t.Fatal("a refused edit changed the index or the record")
	}
}

// TestOffRetriesAFileItCouldNotDelete pins the held-handle case, from a
// legacy library (no record yet): the first off unlinks the index but
// fails to delete the file and says so; the record now names the id;
// a retry once the handle is gone deletes the file and clears the record.
func TestOffRetriesAFileItCouldNotDelete(t *testing.T) {
	dir := withTempRoot(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacy := "00000000-0000-4000-8000-0000000000af"
	if err := os.WriteFile(filepath.Join(dir, legacy+".json"), []byte(`{"inferenceCredentialHelperArgs":["claude-desktop-cred"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := `{"appliedId":"` + legacy + `","entries":[{"id":"` + legacy + `","name":"` + entryName + `","provider":"gateway"}]}`
	if err := os.WriteFile(filepath.Join(dir, "_meta.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := removeFile
	removeFile = func(p string) error {
		if strings.HasSuffix(p, legacy+".json") {
			return os.ErrPermission
		}
		return os.Remove(p)
	}
	if _, err := Remove(); err == nil || !strings.Contains(err.Error(), "re-run") {
		t.Fatalf("first off: %v", err)
	}
	removeFile = prev
	if ids, ok, _ := readOwned(); !ok || !slices.Contains(ids, legacy) {
		t.Fatalf("record after the failed delete = %v (%v)", ids, ok)
	}
	if _, err := Remove(); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if fileExistsT(filepath.Join(dir, legacy+".json")) {
		t.Fatal("the retry left the file")
	}
	if ids, _, _ := readOwned(); slices.Contains(ids, legacy) {
		t.Fatal("the retry left the id in the record")
	}
	if _, err := Remove(); err != nil {
		t.Fatalf("off with nothing left must be a quiet no-op: %v", err)
	}
}

// TestOffKeepsALiveUnlistedConfiguration pins off when appliedId names a
// configuration no entry lists but whose file the app reads: kyacode's
// entry goes, the pointer stays, and the result is the foreign state.
func TestOffKeepsALiveUnlistedConfiguration(t *testing.T) {
	dir := withTempRoot(t)
	id, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	live := "00000000-0000-4000-8000-0000000000b0"
	if err := os.WriteFile(filepath.Join(dir, live+".json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := `{"appliedId":"` + live + `","entries":[{"id":"` + id + `","name":"` + entryName + `"}]}`
	if err := os.WriteFile(filepath.Join(dir, "_meta.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	after, err := Remove()
	if err != nil || after != StateForeign {
		t.Fatalf("off: %v, %v", after, err)
	}
	var m map[string]any
	b, err := os.ReadFile(filepath.Join(dir, "_meta.json"))
	if err != nil || json.Unmarshal(b, &m) != nil || m["appliedId"] != live {
		t.Fatalf("index after off = %s, %v", b, err)
	}
}

// TestOursWithoutItsFileIsNotApplied pins the loader rule for our own
// id: an applied kyacode entry whose file is gone runs nothing, so the
// state is absent (open must not claim gateway mode), and on repairs it.
func TestOursWithoutItsFileIsNotApplied(t *testing.T) {
	dir := withTempRoot(t)
	id, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, id+".json")); err != nil {
		t.Fatal(err)
	}
	if st, _, err := ReadState(); err != nil || st != StateAbsent {
		t.Fatalf("state = %v, %v", st, err)
	}
	if _, err := Apply([]Model{{Name: "m1"}}, "https://g.example", `C:\k\kyacode.exe`); err != nil {
		t.Fatal(err)
	}
	if st, _, _ := ReadState(); st != StateOurs {
		t.Fatalf("after re-on: %v", st)
	}
}

func fileExistsT(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

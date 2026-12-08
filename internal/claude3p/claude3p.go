// Package claude3p owns the Claude Desktop third-party-inference (3P)
// configuration: the two files kyacode writes under
// %LOCALAPPDATA%\Claude-3p\configLibrary (Windows) or
// ~/Library/Application Support/Claude-3p/configLibrary (macOS) so the
// desktop app's Code tab runs on the KYA gateway.
//
// The loader contract is pinned against the installed app binary
// (Claude Desktop 4.4212.0.0, app.asar): the loader does NOT scan the
// directory - it reads _meta.json ({appliedId, entries}), validates
// appliedId against a 36-char UUID-shaped regex, then reads exactly one
// file named <appliedId>.json. The app manifest excludes this directory
// from MSIX filesystem write virtualization (Anthropic's own build
// comment: 3P userData lives in LocalAppData), so files kyacode writes
// to the real path are seen by the packaged app.
//
// The credential never rests in these files: the config points the app
// at kyacode itself as the credential helper
// (inferenceCredentialHelperWindows on Windows, inferenceCredentialHelper
// on macOS, plus the helper args), and the helper
// prints the token from ~/.kyacode/token at call time - unauth and key
// rotation take effect on the helper's next invocation, and the key is
// never DPAPI-sealed into the app's config the way the in-app form
// seals inferenceGatewayApiKey values.
//
// Ownership doctrine (the same shape as the codex desktop registry
// wiring): `on` refuses to touch a configLibrary that already holds a
// configuration kyacode did not write; `off` removes exactly our files
// and never anything the app or the user wrote.
package claude3p

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"kyacode/internal/harness/sandbox"
	"kyacode/internal/rootdir"
)

// platform is the OS whose layout Dir and Build follow: runtime.GOOS in
// production, a seam so the macOS layout is testable on the Linux and
// Windows CI runners.
var platform = runtime.GOOS

// Dir returns the Claude-3p root for the platform. The app computes it
// the same way (pinned against Claude Desktop 18.35363.2, app.asar): on
// win32 %LOCALAPPDATA%\Claude-3p; elsewhere Electron's userData for the
// product "Claude" with "-3p" appended, which on darwin is
// ~/Library/Application Support/Claude-3p. Windows was verified first
// against the MSIX app; macOS reads the identical configLibrary format.
// Linux follows the same rule on Electron's Linux userData
// ($XDG_CONFIG_HOME, else ~/.config): there is no official Linux build,
// so that root is the code's rule, untested against an app.
func Dir() (string, error) {
	switch platform {
	case "windows":
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			return "", fmt.Errorf("LOCALAPPDATA is not set")
		}
		return filepath.Join(local, "Claude-3p"), nil
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "Claude-3p"), nil
	case "linux":
		if x := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(x) {
			return filepath.Join(x, "Claude-3p"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".config", "Claude-3p"), nil
	default:
		return "", fmt.Errorf("the Claude desktop wiring supports Windows, macOS and Linux only (this is %s)", platform)
	}
}

// ConfigLibraryDir is the directory the app's loader reads.
func ConfigLibraryDir() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "configLibrary"), nil
}

// entryName is the display name our configuration carries in _meta.json.
const entryName = "kyacode gateway"

// uuidv4 formats a random RFC 4122 version-4 UUID (the 36-char shape the
// app's loader regex demands).
func uuidv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	h := fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	return h, nil
}

// meta is the _meta.json shape the loader reads: appliedId selects the
// active entry file; every entry id must be listed here.
type meta struct {
	AppliedID string      `json:"appliedId"`
	Entries   []metaEntry `json:"entries"`
}

type metaEntry struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider,omitempty"`
	Note     string `json:"note,omitempty"`
}

// modelEntry is one inferenceModels entry (the modern object form). name
// is the model id the gateway serves; behavesAs gives the session the
// Claude-model behavior (effort control, context assumptions) that
// non-Claude ids otherwise lose; maxEffort lifts the default 'low' cap
// that would otherwise gut the reasoning tiers.
type modelEntry struct {
	Name          string `json:"name"`
	LabelOverride string `json:"labelOverride,omitempty"`
	BehavesAs     string `json:"behavesAs,omitempty"`
	MaxEffort     string `json:"maxEffort,omitempty"`
}

// Model is one picker row kyacode publishes. Name is the id the app sends
// on the wire (and the one its name check judges: a Claude alias when the
// gateway lists one); Label, when set, is what the picker shows instead
// (the app's labelOverride, "Display name"), so an alias row reads as the
// real model behind it.
type Model struct {
	Name  string
	Label string
}

// config is the flat v1 configuration body: the managed-configuration
// key names at the top level, no wrapper. The credential rides the
// helper, never a key field.
type config struct {
	InferenceProvider                string       `json:"inferenceProvider"`
	InferenceGatewayBaseURL          string       `json:"inferenceGatewayBaseUrl"`
	InferenceGatewayAuthScheme       string       `json:"inferenceGatewayAuthScheme"`
	InferenceCredentialKind          string       `json:"inferenceCredentialKind"`
	InferenceCredentialHelper        string       `json:"inferenceCredentialHelper,omitempty"`
	InferenceCredentialHelperWindows string       `json:"inferenceCredentialHelperWindows,omitempty"`
	InferenceCredentialHelperArgs    []string     `json:"inferenceCredentialHelperArgs"`
	InferenceModels                  []modelEntry `json:"inferenceModels"`
	ChatTabEnabled                   bool         `json:"chatTabEnabled"`
}

// HelperArgs is the argument vector the config points the app at: the
// kyacode binary invoked with this subcommand prints the gateway token
// on stdout (the app's documented helper contract: bare token, exit 0).
var HelperArgs = []string{"claude-desktop-cred"}

// Build renders the two files kyacode writes: the _meta.json body and
// the <id>.json configuration body. models are the picker rows in display
// order (the app defaults to the first entry it accepts);
// baseURL is the gateway base WITHOUT /v1 (the app maps it to
// ANTHROPIC_BASE_URL and appends /v1/messages itself); helperPath is the
// absolute path of the kyacode binary acting as the credential helper.
func Build(models []Model, baseURL, helperPath string) (metaBody []byte, id string, cfgBody []byte, err error) {
	if baseURL == "" {
		return nil, "", nil, fmt.Errorf("empty gateway base URL")
	}
	if helperPath == "" {
		return nil, "", nil, fmt.Errorf("empty credential helper path")
	}
	if len(models) == 0 {
		return nil, "", nil, fmt.Errorf("no gateway models to publish (check the gateway with `kyacode doctor`)")
	}
	id, err = uuidv4()
	if err != nil {
		return nil, "", nil, err
	}
	entries := make([]modelEntry, 0, len(models))
	for _, m := range models {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			continue
		}
		label := strings.TrimSpace(m.Label)
		if label == name {
			label = ""
		}
		entries = append(entries, modelEntry{Name: name, LabelOverride: label, BehavesAs: "claude-sonnet-5", MaxEffort: "high"})
	}
	if len(entries) == 0 {
		return nil, "", nil, fmt.Errorf("no usable gateway models to publish")
	}
	cfg := config{
		InferenceProvider:             "gateway",
		InferenceGatewayBaseURL:       baseURL,
		InferenceGatewayAuthScheme:    "bearer",
		InferenceCredentialKind:       "helper-script",
		InferenceCredentialHelperArgs: HelperArgs,
		InferenceModels:               entries,
		// The Chat tab hides in 3P mode unless the profile enables it
		// (field-tested by the omlx writer); with it, the user's chat
		// usage continues through the gateway models.
		ChatTabEnabled: true,
	}
	// The helper key is per platform: the schema's base key
	// inferenceCredentialHelper is the macOS/Linux one, and
	// inferenceCredentialHelperWindows is its win32 platformVariant (its
	// schema demands a drive-letter path, so a POSIX path must never land
	// there). Each platform gets exactly its own key, which keeps the
	// Windows body byte-identical to the verified one.
	if platform == "windows" {
		cfg.InferenceCredentialHelperWindows = helperPath
	} else {
		cfg.InferenceCredentialHelper = helperPath
	}
	cfgBody, err = json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, "", nil, err
	}
	m := meta{
		AppliedID: id,
		Entries:   []metaEntry{{ID: id, Name: entryName, Provider: "gateway"}},
	}
	metaBody, err = json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, "", nil, err
	}
	return metaBody, id, cfgBody, nil
}

// State classifies what the app runs and whose it is.
type State int

const (
	// StateAbsent: nothing is applied (no _meta.json, or an appliedId
	// that names no entry) - the app runs first-party.
	StateAbsent State = iota
	// StateOurs: kyacode's entry is the applied one.
	StateOurs
	// StateOursUnapplied: kyacode's entry exists but another existing
	// entry is applied (the in-app window switched configurations).
	StateOursUnapplied
	// StateForeign: a configuration kyacode did not write is applied.
	StateForeign
	// StateHybrid: _meta.json carries a hybridPointer with a
	// bootstrapUrl, which the app reads BEFORE appliedId - whatever
	// appliedId names is not what the app runs.
	StateHybrid
)

// metaDoc is _meta.json as the app owns it: every top-level key and
// every entry field round-trips untouched, so kyacode's edits never drop
// what the app (or a newer app) keeps there - the hybridPointer, other
// entries, fields this version does not know.
type metaDoc struct {
	raw     map[string]json.RawMessage
	entries []map[string]json.RawMessage
}

func metaPath() (string, error) {
	dir, err := ConfigLibraryDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "_meta.json"), nil
}

// snapshot is one read of _meta.json: its bytes (the optimistic
// concurrency check compares them before publishing) and its parse.
type snapshot struct {
	exists bool
	body   []byte
	doc    *metaDoc
}

func readSnapshot() (snapshot, error) {
	p, err := metaPath()
	if err != nil {
		return snapshot{}, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return snapshot{doc: &metaDoc{raw: map[string]json.RawMessage{}}}, nil
		}
		return snapshot{}, err
	}
	doc := &metaDoc{}
	if err := json.Unmarshal(b, &doc.raw); err != nil {
		return snapshot{}, fmt.Errorf("parse _meta.json: %w", err)
	}
	if doc.raw == nil {
		return snapshot{}, fmt.Errorf("parse _meta.json: not a JSON object")
	}
	if e, has := doc.raw["entries"]; has && string(e) != "null" {
		if err := json.Unmarshal(e, &doc.entries); err != nil {
			return snapshot{}, fmt.Errorf("parse _meta.json entries: %w", err)
		}
	}
	return snapshot{exists: true, body: b, doc: doc}, nil
}

func rawString(m map[string]json.RawMessage, key string) string {
	var v string
	if b, ok := m[key]; ok {
		_ = json.Unmarshal(b, &v)
	}
	return v
}

func (d *metaDoc) applied() string { return rawString(d.raw, "appliedId") }

// hybrid mirrors the app's read: hybridPointer.bootstrapUrl, a
// non-empty string (the app validates the URL further; kyacode treats
// any value as taken over).
func (d *metaDoc) hybrid() bool {
	var hp struct {
		BootstrapURL any `json:"bootstrapUrl"`
	}
	b, ok := d.raw["hybridPointer"]
	if !ok || json.Unmarshal(b, &hp) != nil {
		return false
	}
	u, _ := hp.BootstrapURL.(string)
	return strings.TrimSpace(u) != ""
}

func (d *metaDoc) hasEntry(id string) bool {
	for _, e := range d.entries {
		if id != "" && rawString(e, "id") == id {
			return true
		}
	}
	return false
}

// ErrAmbiguous refuses an index where ownership cannot be told: no
// ownership record yet (a library written before kyacode kept one) and
// more than one entry carrying kyacode's display name - the app's copy
// and rename let a user's own configuration carry that name too.
var ErrAmbiguous = errors.New("several configurations look like the one kyacode wrote and kyacode has no record of which one it was - delete the extra ones in the app, then re-run")

// ours lists the ids of the entries kyacode wrote. The ownership record
// (ids kyacode created, kept under ~/.kyacode) is the authority; a
// display name never is, because the app lets a user copy or rename a
// configuration to any name. Without a record (a library from before
// the record existed) the one entry carrying kyacode's name AND whose
// file carries kyacode's helper wiring is kyacode's - and several are
// ErrAmbiguous.
func ours(d *metaDoc) ([]string, error) {
	rec, ok, err := readOwned()
	if err != nil {
		return nil, err
	}
	var ids []string
	if ok {
		for _, e := range d.entries {
			if id := rawString(e, "id"); slices.Contains(rec, id) {
				ids = append(ids, id)
			}
		}
		return ids, nil
	}
	// Proof, for a library from before the record: kyacode wrote its
	// entry as {id, name: "kyacode gateway", provider: "gateway"}; the
	// app's copy writes {id, name} only (and its rename keeps the other
	// fields), so a copy never carries the provider field, whatever it is
	// named. The claim needs all three marks: that provider, that name,
	// and kyacode's helper wiring in the file. Several such entries, or a
	// file that cannot be read, are never guessed at.
	for _, e := range d.entries {
		id := rawString(e, "id")
		if rawString(e, "provider") != "gateway" || rawString(e, "name") != entryName {
			continue
		}
		wired, err := kyacodeWired(id)
		if err != nil {
			return nil, err
		}
		if wired {
			ids = append(ids, id)
		}
	}
	if len(ids) > 1 {
		return nil, ErrAmbiguous
	}
	return ids, nil
}

// kyacodeWired reports whether an entry file carries kyacode's helper
// wiring (the helper args only kyacode writes): the legacy claim's
// second condition, so a same-named configuration with other content is
// never taken for kyacode's.
func kyacodeWired(id string) (bool, error) {
	if !appliedShape.MatchString(id) {
		return false, nil
	}
	dir, err := ConfigLibraryDir()
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(filepath.Join(dir, id+".json"))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read configuration %s to establish ownership: %w", id, err)
	}
	var c struct {
		Args []string `json:"inferenceCredentialHelperArgs"`
	}
	return json.Unmarshal(b, &c) == nil && slices.Equal(c.Args, HelperArgs), nil
}

// appliedShape is the app loader's appliedId grammar (index.pre.js:
// /^[a-f0-9-]{36}$/); an id outside it is never read.
var appliedShape = regexp.MustCompile(`^[a-f0-9-]{36}$`)

// effective reports whether the app's loader would read a configuration
// for appliedId: it reads <appliedId>.json directly when the id has the
// loader's shape, whether or not an index entry lists it.
func effective(applied string) bool {
	if !appliedShape.MatchString(applied) {
		return false
	}
	dir, err := ConfigLibraryDir()
	if err != nil {
		return false
	}
	fi, err := os.Stat(filepath.Join(dir, applied+".json"))
	return err == nil && fi.Mode().IsRegular()
}

// classify decides the state of one snapshot.
func classify(d *metaDoc, mine []string) (State, string) {
	applied := d.applied()
	switch {
	case d.hybrid():
		return StateHybrid, applied
	case !effective(applied):
		// The loader reads appliedId's file only: with no such file it
		// runs no local configuration - whoever's id it is.
		return StateAbsent, applied
	case slices.Contains(mine, applied):
		return StateOurs, applied
	case len(mine) > 0:
		return StateOursUnapplied, applied
	}
	return StateForeign, applied
}

// ReadState classifies the current configLibrary without touching it.
func ReadState() (State, string, error) {
	snap, err := readSnapshot()
	if err != nil {
		return StateAbsent, "", err
	}
	mine, err := ours(snap.doc)
	if err != nil {
		return StateAbsent, "", err
	}
	st, applied := classify(snap.doc, mine)
	return st, applied, nil
}

// publish replaces _meta.json atomically (a temp file renamed over it,
// so a crash never leaves a truncated index) - but only while the file
// still holds the snapshot's bytes: if the app (or another kyacode)
// changed it since the read, nothing is written and the caller retries
// from a fresh read rather than overwriting the newer index.
func publish(snap snapshot, d *metaDoc) error {
	p, err := metaPath()
	if err != nil {
		return err
	}
	entries := []byte("[]")
	if len(d.entries) > 0 {
		if entries, err = json.Marshal(d.entries); err != nil {
			return err
		}
	}
	d.raw["entries"] = entries
	body, err := json.MarshalIndent(d.raw, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "._meta.kyacode-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(body, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	beforePublish()
	if err := checkUnchanged(p, snap); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// beforePublish runs between the edit and the unchanged check; a seam
// so tests can interpose a concurrent writer.
var beforePublish = func() {}

// ErrChanged: the index moved between kyacode's read and its write.
var ErrChanged = errors.New("the configuration index changed while kyacode was editing it (the app saved a configuration?) - nothing was written; re-run the command")

func checkUnchanged(p string, snap snapshot) error {
	now, err := os.ReadFile(p)
	switch {
	case err != nil && os.IsNotExist(err) && !snap.exists:
		return nil
	case err != nil && os.IsNotExist(err):
		return ErrChanged
	case err != nil:
		return err
	case !snap.exists || string(now) != string(snap.body):
		return ErrChanged
	}
	return nil
}

// ErrForeign is the refusal for a configLibrary where a configuration
// kyacode did not write is in charge: the in-app window's work is never
// clobbered.
var ErrForeign = errors.New("configLibrary holds a non-kyacode configuration")

// Apply writes a fresh entry file (0600, BOM-less UTF-8 - a BOM is
// reported to break the app's JSON parse) and then publishes _meta.json
// pointing at it, so the loader's single-file read always sees a
// complete pair. Only kyacode's own entries are replaced: other entries
// and every other key survive. One snapshot decides and is merged; a
// concurrent change aborts (ErrChanged). Refuses when a foreign
// configuration or a hybrid pointer is in charge.
func Apply(models []Model, baseURL, helperPath string) (string, error) {
	unlock, err := lockEdits()
	if err != nil {
		return "", err
	}
	defer unlock()
	snap, err := readSnapshot()
	if err != nil {
		return "", err
	}
	mine, err := ours(snap.doc)
	if err != nil {
		return "", err
	}
	switch state, applied := classify(snap.doc, mine); state {
	case StateHybrid:
		return "", fmt.Errorf("%w: the app follows a hybrid configuration pointer in _meta.json - use the in-app window or remove it first", ErrForeign)
	case StateOursUnapplied, StateForeign:
		return "", fmt.Errorf("%w: applied configuration id %q is not kyacode's - use the in-app window or remove it first", ErrForeign, applied)
	}
	dir, err := ConfigLibraryDir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_, id, cfgBody, err := Build(models, baseURL, helperPath)
	if err != nil {
		return "", err
	}
	entryPath := filepath.Join(dir, id+".json")
	if err := os.WriteFile(entryPath, append(cfgBody, '\n'), 0o600); err != nil {
		return "", err
	}
	// Record ownership BEFORE the index names the entry: a crash in
	// between leaves a recorded id the index lacks (harmless), never an
	// indexed entry kyacode cannot prove it wrote. The record carries the
	// ids this edit starts from (mine), so a library from before the
	// record existed keeps its claim if the publish below fails; a
	// failure restores the record exactly as it was.
	prevRec, hadRec, err := readOwned()
	if err != nil {
		os.Remove(entryPath)
		return "", err
	}
	restore := func() {
		if hadRec {
			_ = writeOwned(prevRec)
		} else {
			_ = removeOwned()
		}
	}
	if err := writeOwned(union(prevRec, mine, []string{id})); err != nil {
		os.Remove(entryPath)
		restore()
		return "", err
	}
	kept := snap.doc.entries[:0:0]
	for _, e := range snap.doc.entries {
		if !slices.Contains(mine, rawString(e, "id")) {
			kept = append(kept, e)
		}
	}
	ourEntry, err := json.Marshal(metaEntry{ID: id, Name: entryName, Provider: "gateway"})
	if err != nil {
		os.Remove(entryPath)
		return "", err
	}
	var e map[string]json.RawMessage
	if err := json.Unmarshal(ourEntry, &e); err != nil {
		os.Remove(entryPath)
		return "", err
	}
	snap.doc.entries = append(kept, e)
	snap.doc.raw["appliedId"], _ = json.Marshal(id)
	if err := publish(snap, snap.doc); err != nil {
		os.Remove(entryPath)
		restore()
		return "", err
	}
	// Re-on: kyacode's previous entries left the index above; their
	// files go too (a new id would otherwise orphan them in the
	// directory the app's window lists). An id whose file could not be
	// deleted stays in the record, so a later off retries it.
	gone, _ := removeEntryFiles(dir, without(mine, id))
	_ = dropOwned(gone)
	return id, nil
}

// removeEntryFiles deletes the entry files of ids and returns the ids
// whose files are gone (deleted or already absent) and the first error.
func removeEntryFiles(dir string, ids []string) ([]string, error) {
	var gone []string
	var first error
	for _, o := range ids {
		if o == "" || strings.ContainsAny(o, `/\.`) {
			continue
		}
		err := removeFile(filepath.Join(dir, o+".json"))
		if err == nil || os.IsNotExist(err) {
			gone = append(gone, o)
		} else if first == nil {
			first = err
		}
	}
	return gone, first
}

// removeFile is os.Remove; a seam so tests can make a deletion fail the
// way a held Windows handle does.
var removeFile = os.Remove

func without(ids []string, drop string) []string {
	out := ids[:0:0]
	for _, id := range ids {
		if id != drop {
			out = append(out, id)
		}
	}
	return out
}

func union(lists ...[]string) []string {
	var out []string
	for _, l := range lists {
		for _, id := range l {
			if id != "" && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// lockEdits serialises kyacode's own edits of the library and the
// ownership record across processes (two `claude-desktop` commands at
// once). The app does not take this lock; publish's unchanged check is
// the guard against the app.
func lockEdits() (func(), error) {
	d, err := rootdir.Path()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(d, "claude-desktop.lock")
	l, err := sandbox.LockFile(lockPath)
	if errors.Is(err, sandbox.ErrLocked) {
		return nil, fmt.Errorf("another kyacode claude-desktop command is editing the configuration - wait for it, then re-run")
	}
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	return func() { l.Release() }, nil
}

// Remove deletes exactly kyacode's entries and their files. Everything
// else in _meta.json survives; if kyacode's entry was the applied one,
// appliedId moves to the first surviving entry (or is dropped when none
// survives). _meta.json itself goes only when nothing but kyacode's
// entries and appliedId was in it. Returns the state the app is left
// in, so the caller can say what the app will run. A library with
// nothing of kyacode's is refused.
func Remove() (State, error) {
	unlock, err := lockEdits()
	if err != nil {
		return StateAbsent, err
	}
	defer unlock()
	dir, err := ConfigLibraryDir()
	if err != nil {
		return StateAbsent, err
	}
	snap, err := readSnapshot()
	if err != nil {
		return StateAbsent, err
	}
	mine, err := ours(snap.doc)
	if err != nil {
		return StateAbsent, err
	}
	if len(mine) == 0 {
		// Leftovers: recorded ids the index no longer names whose files
		// an earlier run could not delete (a held Windows handle). Clean
		// them; otherwise there is nothing of kyacode's here.
		rec, _, _ := readOwned()
		var left []string
		for _, id := range rec {
			if appliedShape.MatchString(id) && fileExists(filepath.Join(dir, id+".json")) && !snap.doc.hasEntry(id) && id != snap.doc.applied() {
				left = append(left, id)
			}
		}
		if len(left) == 0 {
			if !snap.exists {
				return StateAbsent, nil
			}
			return StateAbsent, fmt.Errorf("no kyacode entry in the configLibrary - nothing of ours to remove")
		}
		gone, ferr := removeEntryFiles(dir, left)
		_ = dropOwned(gone)
		if ferr != nil {
			return StateAbsent, fmt.Errorf("remove kyacode's leftover configuration files (re-run `claude-desktop off` once nothing holds them): %w", ferr)
		}
		st, _ := classify(snap.doc, nil)
		return st, nil
	}
	// Persist the claim first: a library from before the record existed
	// gets one now, so a file deletion that fails below can be retried
	// even after the index stops naming it.
	prevRec, _, err := readOwned()
	if err != nil {
		return StateAbsent, err
	}
	if err := writeOwned(union(prevRec, mine)); err != nil {
		return StateAbsent, err
	}
	var remaining []map[string]json.RawMessage
	for _, e := range snap.doc.entries {
		if !slices.Contains(mine, rawString(e, "id")) {
			remaining = append(remaining, e)
		}
	}
	others := 0
	for k := range snap.doc.raw {
		if k != "appliedId" && k != "entries" {
			others++
		}
	}
	applied := snap.doc.applied()
	appliedOurs := slices.Contains(mine, applied)
	// _meta.json goes only when nothing else lives in it: no other
	// entry, no other key, and no appliedId that names a configuration
	// still in charge (the loader reads <appliedId>.json even when no
	// entry lists it).
	if len(remaining) == 0 && others == 0 && (appliedOurs || !effective(applied)) {
		if err := checkUnchanged(filepath.Join(dir, "_meta.json"), snap); err != nil {
			return StateAbsent, err
		}
		if err := os.Remove(filepath.Join(dir, "_meta.json")); err != nil && !os.IsNotExist(err) {
			return StateAbsent, err
		}
	} else {
		snap.doc.entries = remaining
		if appliedOurs {
			if len(remaining) > 0 {
				snap.doc.raw["appliedId"], _ = json.Marshal(rawString(remaining[0], "id"))
			} else {
				delete(snap.doc.raw, "appliedId")
			}
		}
		if err := publish(snap, snap.doc); err != nil {
			return StateAbsent, err
		}
	}
	gone, ferr := removeEntryFiles(dir, mine)
	_ = dropOwned(gone)
	if ferr != nil {
		return StateAbsent, fmt.Errorf("the index no longer names kyacode's configuration, but its file could not be deleted (re-run `claude-desktop off` once nothing holds it): %w", ferr)
	}
	st, _ := classify(snap.doc, nil)
	return st, nil
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// ownedRecordName is kyacode's own record of the configuration ids it
// created, under ~/.kyacode (never in the app's directory).
const ownedRecordName = "claude-desktop-owned.json"

// ownedPath is a seam for tests.
var ownedPath = func() (string, error) {
	d, err := rootdir.Path()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, ownedRecordName), nil
}

type ownedRecord struct {
	IDs []string `json:"ids"`
}

func readOwned() ([]string, bool, error) {
	p, err := ownedPath()
	if err != nil {
		return nil, false, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	var r ownedRecord
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, false, fmt.Errorf("parse %s: %w", p, err)
	}
	return r.IDs, true, nil
}

func writeOwned(ids []string) error {
	p, err := ownedPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if ids == nil {
		ids = []string{}
	}
	body, err := json.MarshalIndent(ownedRecord{IDs: ids}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ownedRecordName+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(body, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func removeOwned() error {
	p, err := ownedPath()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func dropOwned(drop []string) error {
	ids, ok, err := readOwned()
	if err != nil || !ok {
		return err
	}
	kept := ids[:0:0]
	for _, id := range ids {
		if !slices.Contains(drop, id) {
			kept = append(kept, id)
		}
	}
	return writeOwned(kept)
}

// DeploymentMode reads the deploymentMode the in-app chooser persists in
// Claude-3p/claude_desktop_config.json (the app's own file, which kyacode
// only reads). "1p" means the user picked claude.ai there, and the app
// then boots first-party even with a configLibrary applied. An absent
// file or key reads as "".
func DeploymentMode() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(d, "claude_desktop_config.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	var v struct {
		DeploymentMode any `json:"deploymentMode"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return "", fmt.Errorf("parse claude_desktop_config.json: %w", err)
	}
	if s, ok := v.DeploymentMode.(string); ok {
		return s, nil
	}
	return "", nil
}

// ManagedPrefsRoot is where macOS MDM delivers managed preferences: the
// app reads com.anthropic.claudefordesktop.plist there (machine-wide and
// per user), and a managed configuration replaces the local
// configLibrary entirely. Exported as a seam for tests.
var ManagedPrefsRoot = "/Library/Managed Preferences"

// ManagedPrefs lists the MDM plists that would override the local
// configLibrary on macOS (empty elsewhere and when none exist).
func ManagedPrefs() []string {
	if platform != "darwin" {
		return nil
	}
	var out []string
	const name = "com.anthropic.claudefordesktop.plist"
	candidates := []string{filepath.Join(ManagedPrefsRoot, name)}
	if u := os.Getenv("USER"); u != "" {
		candidates = append(candidates, filepath.Join(ManagedPrefsRoot, u, name))
	}
	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			out = append(out, c)
		}
	}
	return out
}

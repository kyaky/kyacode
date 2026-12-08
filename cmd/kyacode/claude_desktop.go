package main

// cmdClaudeDesktop: the Claude Desktop third-party-inference wiring.
// Unlike the codex desktop route (a registry override + spawn-time
// discrimination), Claude's 3P mode is configured by two files under
// %LOCALAPPDATA%\Claude-3p\configLibrary and applies app-wide at the
// next launch: the whole app - Chat included - runs on the gateway, the
// claude.ai sign-in is bypassed, and there is no per-instance
// coexistence to be had. `on` says so loudly.
//
// The credential never rests in the config: inferenceCredentialHelper
// points the app at kyacode itself, and `claude-desktop-cred` prints
// the token from ~/.kyacode/token at call time (the app's documented
// helper contract: bare token on stdout, exit 0). Unauth and key
// rotation take effect on the helper's next invocation.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"kyacode/internal/claude3p"
	"kyacode/internal/config"
	"kyacode/internal/gateway"
	"kyacode/internal/harness"
	"kyacode/internal/procctl"
)

func cmdClaudeDesktop(args []string, ch channels) error {
	action, rest := args[0], args[1:]
	switch action {
	case "on":
		// The shape gate bounds the rest at one: the optional model leads
		// the configured rows (the app defaults to the first row it
		// accepts). An argument that trims to empty is the quoting-bug
		// family (a wrapping script's "$MODEL" with the variable unset),
		// and it must refuse
		// ahead of the endpoint resolution, never silently degrade into
		// the catalog's sorted-first default.
		model := ""
		if len(rest) == 1 {
			model = strings.TrimSpace(rest[0])
			if model == "" {
				return fmt.Errorf("empty <model> argument")
			}
		}
		return cmdClaudeDesktopOn(model, ch)
	case "off":
		if err := modellessRefusal(action, rest); err != nil {
			return err
		}
		return cmdClaudeDesktopOff(ch)
	case "status":
		if err := modellessRefusal(action, rest); err != nil {
			return err
		}
		return cmdClaudeDesktopStatus(ch)
	case "open":
		if err := modellessRefusal(action, rest); err != nil {
			return err
		}
		return cmdClaudeDesktopOpen(ch)
	default:
		return fmt.Errorf("unknown claude-desktop action %q (want on, off, status or open)", action)
	}
}

// modellessRefusal is the loud stray-model guard for the actions that
// take no model (the shape gate bounds the argv but cannot know the
// action/model split): a silent ignore would pin nothing and look like
// success.
func modellessRefusal(action string, rest []string) error {
	if len(rest) == 0 {
		return nil
	}
	return fmt.Errorf("claude-desktop %s takes no model argument (got %s) - the optional model belongs to `on`", action, strings.Join(rest, " "))
}

// cmdClaudeDesktopOn writes the 3P configuration: the model list is
// fetched live from the gateway in the Anthropic shape (the app speaks
// the Anthropic wire, and only that listing carries Claude aliases), the
// helper is the running kyacode binary, and the app-wide semantics are
// printed loudly before anything is launched. The picker is load-bearing:
// the app refuses a gateway model id that does not look like an Anthropic
// model (glm/qwen ids fail its name check), so when the gateway lists
// Claude aliases the picker carries the aliases, each labelled with the
// real model behind it (claudeDesktopPicker). The optional model argument
// moves the operator's choice to the first configured row (the app's
// default is the first row it accepts), matched by row id or by the real
// model a row is labelled with; the rest
// of the rows still list, because the picker's rows are choices, not
// defaults. A model no row carries is refused - a default naming an
// unserved id would boot the app into dead calls.
func cmdClaudeDesktopOn(model string, ch channels) error {
	ep, err := resolveEndpoint()
	if err != nil {
		return err
	}
	catalog, err := ep.Base().AnthropicModels()
	if err != nil {
		return fmt.Errorf("fetch the gateway model list: %w (check the gateway with `kyacode doctor`)", err)
	}
	rows, aliased := claudeDesktopPicker(catalog)
	if model != "" {
		idx := slices.IndexFunc(rows, func(r claude3p.Model) bool { return r.Name == model })
		if idx < 0 {
			idx = slices.IndexFunc(rows, func(r claude3p.Model) bool { return r.Label == model })
		}
		if idx < 0 {
			return fmt.Errorf("claude-desktop on: no Desktop picker row matches %q (the rows are the chat models and Claude aliases of the gateway's Anthropic-shaped list; `kyacode models` shows the OpenAI list, which may differ)", model)
		}
		pinned := rows[idx]
		rows = append([]claude3p.Model{pinned}, slices.Delete(slices.Clone(rows), idx, idx+1)...)
	}
	helper, err := os.Executable()
	if err != nil {
		return err
	}
	id, err := claude3p.Apply(rows, ep.BaseURL, helper)
	if err != nil {
		return err
	}
	fmt.Fprintln(ch.stdout, "claude desktop wired: the app switches ENTIRELY to the gateway at its next launch")
	fmt.Fprintf(ch.stdout, "  applied configuration: %s.json (model picker carries %d gateway models, effort up to high)\n", id, len(rows))
	bare := len(rows) - aliased
	switch {
	case aliased > 0 && bare == 0:
		fmt.Fprintf(ch.stdout, "  claude aliases: all %d rows use the gateway's Claude alias as the model id and show the real model as the label\n", aliased)
	case aliased > 0:
		fmt.Fprintf(ch.stdout, "  claude aliases: %d rows use the gateway's Claude alias as the model id; %d rows keep their own id (no alias), and the app hides any of those that do not look like Anthropic models\n", aliased, bare)
	default:
		fmt.Fprintln(ch.stdout, "  note: the gateway lists no Claude aliases; the app hides ids that do not look like Anthropic models (glm/qwen ids among them) - ask the gateway operator to enable Claude aliases")
	}
	if len(rows) > 0 {
		if model != "" {
			fmt.Fprintf(ch.stdout, "  first configured row: %s (your model argument leads the list; the app's default is its first row it accepts)\n", claudeDesktopRowName(rows[0]))
		} else {
			fmt.Fprintf(ch.stdout, "  first configured row: %s (the alphabetically first chat model; pass a model to `on` to pin your own)\n", claudeDesktopRowName(rows[0]))
		}
	}
	fmt.Fprintf(ch.stdout, "  credential: the app calls this kyacode binary as its credential helper - the key lives only in ~/.kyacode/token\n")
	fmt.Fprintln(ch.stdout, "  semantics: the claude.ai sign-in is bypassed, chat runs on gateway models, cloud environments and Computer Use are unavailable")
	fmt.Fprintln(ch.stdout, "  launch with: kyacode claude-desktop open")
	fmt.Fprintln(ch.stdout, "  revert with: kyacode claude-desktop off (the app returns to its sign-in screen)")
	return nil
}

// claudeDesktopPicker turns the Anthropic-shaped catalog into picker rows
// and reports how many are Claude aliases. An alias row (served_model
// set) keeps the alias as its wire id and shows the served model as its
// label; a real model that some alias already serves is dropped, because
// the alias is the row the app accepts and listing both would only add a
// row the app refuses. Every other real model keeps its own id, unlabelled
// (a gateway without aliases publishes exactly what it did before). The
// chat filter judges the real model (served_model for an alias), so an
// alias of an embedding model never reaches the picker. Rows sort by the
// model the operator recognizes (the label, else the id), so the first
// configured row is the alphabetically first real model either way (the
// app's default is the first row it accepts).
func claudeDesktopPicker(catalog []gateway.CatalogEntry) (rows []claude3p.Model, aliased int) {
	served := map[string]bool{}
	for _, e := range catalog {
		if e.ServedModel != "" && harness.GatewayChatModel(e.ServedModel) {
			served[e.ServedModel] = true
		}
	}
	for _, e := range catalog {
		switch {
		case e.ServedModel != "":
			if !harness.GatewayChatModel(e.ServedModel) {
				continue
			}
			rows = append(rows, claude3p.Model{Name: e.ID, Label: e.ServedModel})
			aliased++
		case served[e.ID]:
			continue
		case harness.GatewayChatModel(e.ID):
			rows = append(rows, claude3p.Model{Name: e.ID})
		}
	}
	slices.SortStableFunc(rows, func(a, b claude3p.Model) int {
		if c := strings.Compare(claudeDesktopSortKey(a), claudeDesktopSortKey(b)); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return rows, aliased
}

func claudeDesktopSortKey(r claude3p.Model) string {
	if r.Label != "" {
		return r.Label
	}
	return r.Name
}

// claudeDesktopRowName renders a picker row for stdout: the wire id, plus
// the real model behind it when the row is an alias.
func claudeDesktopRowName(r claude3p.Model) string {
	if r.Label != "" && r.Label != r.Name {
		return fmt.Sprintf("%s (%s)", r.Name, r.Label)
	}
	return r.Name
}

func cmdClaudeDesktopOff(ch channels) error {
	if err := claude3p.Remove(); err != nil {
		return err
	}
	fmt.Fprintln(ch.stdout, "claude desktop wiring removed (the app returns to its sign-in screen at the next launch)")
	return nil
}

// cmdClaudeDesktopStatus reports the wiring layers, including whether
// the applied configuration is still ours (the in-app configuration
// window can flip appliedId out from under us).
func cmdClaudeDesktopStatus(ch channels) error {
	state, applied, err := claude3p.ReadState()
	if err != nil {
		return err
	}
	switch state {
	case claude3p.StateAbsent:
		fmt.Fprintln(ch.stdout, "config:   absent (the app runs first-party)")
	case claude3p.StateOurs:
		fmt.Fprintf(ch.stdout, "config:   kyacode's configuration is applied (%s.json)\n", applied)
	case claude3p.StateOursUnapplied:
		fmt.Fprintf(ch.stdout, "config:   kyacode's entry exists but another configuration is applied (%s.json) - re-run `claude-desktop on` to re-apply\n", applied)
	case claude3p.StateForeign:
		fmt.Fprintf(ch.stdout, "config:   a non-kyacode configuration is applied (%s.json) - kyacode will not touch it\n", applied)
	}
	helper, err := os.Executable()
	if err == nil {
		fmt.Fprintf(ch.stdout, "helper:   %s claude-desktop-cred\n", helper)
	}
	return nil
}

// cmdClaudeDesktopOpen launches the desktop app (which reads the 3P
// config at launch). The app outlives the launcher.
func cmdClaudeDesktopOpen(ch channels) error {
	state, _, err := claude3p.ReadState()
	if err != nil {
		return err
	}
	if state != claude3p.StateOurs {
		return fmt.Errorf("the claude desktop wiring is not applied - run `kyacode claude-desktop on` first")
	}
	exe, err := claudeDesktopAppExe()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe)
	procctl.ConfigureGroup(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch %s: %w", exe, err)
	}
	fmt.Fprintf(ch.stdout, "claude desktop launched (3P mode; the Code tab runs on the gateway)\n")
	return nil
}

// cmdClaudeDesktopCred is the credential helper the app invokes: the
// gateway token, bare, on stdout, nothing else - the helper contract
// rejects any other output shape. Errors ride stderr through the normal
// command failure path.
func cmdClaudeDesktopCred(ch channels) error {
	tok, err := config.Token()
	if err != nil {
		return err
	}
	fmt.Fprint(ch.stdout, tok)
	return nil
}

// claudeDesktopAppExe resolves the installed desktop app's executable
// through the package data Windows exposes via PowerShell (the
// manifest's Application entry declares app\\Claude.exe).
func claudeDesktopAppExe() (string, error) {
	out, err := exec.Command("powershell", "-NoProfile", "-Command",
		"(Get-AppxPackage Claude).InstallLocation").Output()
	if err != nil {
		return "", fmt.Errorf("locate the Claude desktop app (Get-AppxPackage): %w", err)
	}
	loc := strings.TrimSpace(string(out))
	if loc == "" {
		return "", fmt.Errorf("the Claude desktop app is not installed (Get-AppxPackage Claude returned nothing)")
	}
	exe := filepath.Join(loc, "app", "Claude.exe")
	if fi, err := os.Stat(exe); err == nil && !fi.IsDir() {
		return exe, nil
	}
	return "", fmt.Errorf("no Claude.exe under %s", loc)
}

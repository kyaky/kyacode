package main

// cmdDesktop: the ChatGPT/Codex desktop-app wiring surface. On Windows
// the desktop route is the shim + registry design from the 2026-11-02
// research verdict: MSIX activation rebuilds the app's process
// environment from the registry, so CODEX_CLI_PATH is the only channel
// that reaches the host's backend selection, and the shim's spawn-time
// ancestry check (the electron-profile marker) keeps the user's everyday
// signed-in instance on vanilla behavior while kyacode-launched
// instances run on the gateway home. On macOS the same actions drive the
// separate app instance whose environment selects the shim
// (desktop_mac.go).
//
// On both platforms `codex-desktop on [model]` BUILDS the desktop app's
// own gateway home (shim.DesktopHomeName) from the current gateway and
// auth, so the gateway URL, model and catalog follow the kyacode
// configuration; the home is kept apart from the editor's codex-gui
// home. `open` refuses a home whose persisted gateway URL no longer
// matches the configured gateway.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"kyacode/internal/harness"
	"kyacode/internal/harness/sandbox"
	"kyacode/internal/procctl"
	"kyacode/internal/shim"
)

// Desktop seams: hermetic tests drive the Windows route on every CI
// runner, where the real registry and app lookup are Windows-only.
var (
	desktopCLIPATHState   = shim.DesktopCLIPATHState
	desktopRegistryOn     = shim.DesktopRegistryOn
	desktopRegistryOff    = shim.DesktopRegistryOff
	desktopManagedRuntime = shim.DesktopManagedRuntime
	desktopEngineCheck    = shim.DesktopEngine
	desktopAppExeResolve  = desktopAppExe
	desktopGatewayRunning = desktopGatewayInstanceRunning
	desktopLaunchApp      = func(exe, profile string) error {
		cmd := exec.Command(exe, "--user-data-dir="+profile)
		procctl.ConfigureGroup(cmd)
		return cmd.Start()
	}
)

// desktopGatewayInstanceRunning reports whether any ChatGPT.exe process
// carries the dedicated gateway profile on its command line: Electron's
// single-instance lock would forward `open` to that existing instance,
// which keeps its old CODEX_HOME and model catalog, so `open` refuses
// until it is fully quit.
func desktopGatewayInstanceRunning() (bool, error) {
	if runtime.GOOS != "windows" {
		return false, nil
	}
	script := `$m = $env:KYACODE_CHECK_MARKER
$p = Get-CimInstance Win32_Process -Filter "Name='ChatGPT.exe'" | Where-Object { $_.CommandLine -and ($_.CommandLine -like "*$m*") }
if ($p) { 'yes' } else { 'no' }`
	cmd := exec.Command("powershell", "-NoProfile", "-Command", script)
	cmd.Env = append(os.Environ(), "KYACODE_CHECK_MARKER="+shim.ElectronProfileDirValue())
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("check for a running desktop gateway instance: %w", err)
	}
	return strings.TrimSpace(string(out)) == "yes", nil
}

func cmdDesktop(args []string, ch channels) error {
	if len(args) == 0 {
		return fmt.Errorf("codex-desktop needs an action: on, off, status or open")
	}
	action, rest := args[0], args[1:]
	if runtime.GOOS == "darwin" {
		return cmdDesktopMac(action, rest, ch)
	}
	if action == "on" {
		model := ""
		if len(rest) == 1 {
			model = strings.TrimSpace(rest[0])
			if model == "" {
				return fmt.Errorf("empty <model> argument")
			}
		}
		return cmdDesktopOn(model, ch)
	}
	if len(rest) > 0 {
		return fmt.Errorf("codex-desktop %s takes no model argument (got %s) - the model belongs to `on`", action, strings.Join(rest, " "))
	}
	switch action {
	case "off":
		return cmdDesktopOff(ch)
	case "status":
		return cmdDesktopStatus(ch)
	case "open":
		return cmdDesktopOpen(ch)
	default:
		return fmt.Errorf("unknown codex-desktop action %q (want on, off, status or open)", action)
	}
}

// cmdDesktopOn builds the desktop app's own gateway home from the current
// gateway and auth, records the app's managed engine, installs the shim
// and registers the CODEX_CLI_PATH override. model may be empty: the home
// keeps its current model when the gateway still serves it, else the first
// chat model from the gateway list is used. The home is rebuilt under its
// lease: a running gateway desktop instance is refused rather than rewired
// under it.
func cmdDesktopOn(model string, ch channels) error {
	// Refuse a foreign CODEX_CLI_PATH before touching the home or shim.
	cur, ours, err := desktopCLIPATHState()
	if err != nil {
		return err
	}
	if strings.TrimSpace(cur) != "" && !ours {
		return fmt.Errorf("CODEX_CLI_PATH is already set to %q - kyacode does not overwrite another tool's override", cur)
	}
	ep, err := resolveEndpoint()
	if err != nil {
		return err
	}
	model, err = desktopModelForBuild(ep, model)
	if err != nil {
		return err
	}
	engine, err := desktopManagedRuntime()
	if err != nil {
		return err
	}
	verified, err := shim.VerifiedEngine(engine, func(string) error { return nil })
	if err != nil {
		return err
	}
	home, version, err := harness.PrepareCodexDesktopHome(ep, model, engine, verified)
	if err != nil {
		return err
	}
	if err := desktopRegistryOn(); err != nil {
		return err
	}
	dst, _ := shim.ExePath()
	if version == "" {
		version = "unknown version"
	}
	fmt.Fprintln(ch.stdout, "desktop ready: the desktop app's gateway home is built for the current gateway")
	fmt.Fprintf(ch.stdout, "  home:     %s (model %s, no key stored there)\n", home, model)
	fmt.Fprintf(ch.stdout, "  engine:   %s (%s)\n", engine, version)
	fmt.Fprintf(ch.stdout, "  override: CODEX_CLI_PATH=%s\n", dst)
	fmt.Fprintln(ch.stdout, "  everyday desktop instances keep their vanilla engine; kyacode-launched ones run on the gateway home")
	fmt.Fprintln(ch.stdout, "  launch a gateway instance with: kyacode codex-desktop open")
	fmt.Fprintln(ch.stdout, "  revoke with: kyacode codex-desktop off")
	if editorHome, herr := shim.HomeDir(); herr == nil {
		if held, lerr := sandbox.LeaseHeld(editorHome); lerr == nil && held {
			fmt.Fprintln(ch.stdout, "  note: a Codex engine is live on the editor's codex-gui home (a VS Code Codex panel, or an older gateway desktop instance); if an older gateway desktop window is open, quit it fully before launching")
		}
	}
	return nil
}

func cmdDesktopOff(ch channels) error {
	if err := desktopRegistryOff(); err != nil {
		return err
	}
	fmt.Fprintln(ch.stdout, "desktop wiring removed (CODEX_CLI_PATH restored to its prior state)")
	return nil
}

// cmdDesktopStatus reports every wiring fact the route depends on,
// including whether the desktop home's persisted gateway matches the
// configured one.
func cmdDesktopStatus(ch channels) error {
	dst, err := shim.ExePath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		fmt.Fprintf(ch.stdout, "shim:     installed at %s\n", dst)
	} else {
		fmt.Fprintf(ch.stdout, "shim:     missing (run `kyacode codex-desktop on`)\n")
	}
	enabled := false
	if p, err := shim.EnableFlagPath(); err == nil {
		if _, err := os.Stat(p); err == nil {
			enabled = true
		}
	}
	fmt.Fprintf(ch.stdout, "engine flag: %v\n", enabled)
	cur, ours, err := desktopCLIPATHState()
	if err != nil {
		return err
	}
	switch {
	case cur == "":
		fmt.Fprintln(ch.stdout, "registry: CODEX_CLI_PATH absent (desktop app runs its own engine)")
	case ours:
		fmt.Fprintln(ch.stdout, "registry: CODEX_CLI_PATH points at the kyacode shim")
	default:
		fmt.Fprintf(ch.stdout, "registry: CODEX_CLI_PATH is foreign (%s) - not kyacode's\n", cur)
	}
	if running, err := desktopGatewayRunning(); err == nil && running {
		fmt.Fprintln(ch.stdout, "instance: a gateway desktop instance is running (quit it fully to load rebuilt wiring)")
	}
	home, err := shim.DesktopHomeDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); err != nil {
		fmt.Fprintln(ch.stdout, "home:     missing (run `kyacode codex-desktop on` to materialise it)")
		return nil
	}
	builtFor, model, want, stale, gerr := desktopHomeGateway(home)
	if model == "" {
		model = "<unset>"
	}
	fmt.Fprintf(ch.stdout, "home:     %s (model %s)\n", home, model)
	switch {
	case gerr != nil:
		fmt.Fprintf(ch.stdout, "gateway:  cannot compare the home with the configured gateway (%v)\n", gerr)
	case builtFor == "":
		fmt.Fprintln(ch.stdout, "gateway:  the home carries no gateway base_url - run `kyacode codex-desktop on` to rebuild it")
	case stale:
		fmt.Fprintf(ch.stdout, "gateway:  STALE - home built for %s, configured gateway is %s; run `kyacode codex-desktop on`\n", builtFor, want)
	default:
		fmt.Fprintf(ch.stdout, "gateway:  current (%s)\n", builtFor)
	}
	if engine, err := desktopEngineCheck(home); err != nil {
		fmt.Fprintf(ch.stdout, "engine:   %v\n", err)
	} else {
		fmt.Fprintf(ch.stdout, "engine:   %s (current managed runtime, fingerprint verified)\n", engine)
	}
	return nil
}

// cmdDesktopOpen launches a gateway desktop instance on the dedicated
// electron profile whose marker the shim's ancestry check reads. Requires
// the wiring (`codex-desktop on`), the desktop home, a home built for the
// gateway currently configured, and the engine record the shim will
// validate at spawn. It never rewrites the home: a changed managed
// runtime is refused so the engine and its harvested catalog are rebuilt
// together by `codex-desktop on`.
func cmdDesktopOpen(ch channels) error {
	cur, ours, err := desktopCLIPATHState()
	if err != nil {
		return err
	}
	if cur == "" || !ours {
		return fmt.Errorf("the desktop wiring is off - run `kyacode codex-desktop on` first (current CODEX_CLI_PATH: %s)", displayValue(cur))
	}
	home, err := shim.DesktopHomeDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); err != nil {
		return fmt.Errorf("no gateway desktop home yet - run `kyacode codex-desktop on` first")
	}
	if err := requireDesktopHomeCurrent(home); err != nil {
		return err
	}
	if _, err := desktopEngineCheck(home); err != nil {
		return err
	}
	exe, err := desktopAppExeResolve()
	if err != nil {
		return err
	}
	switch running, err := desktopGatewayRunning(); {
	case err != nil:
		fmt.Fprintf(ch.stdout, "warning: could not check for a running desktop instance (%v); if the window shows old wiring, quit the app fully and reopen\n", err)
	case running:
		return fmt.Errorf("a gateway desktop instance is already running (profile %s) - quit it fully (including the tray/background process), then re-run `kyacode codex-desktop open` so the rebuilt home is loaded", shim.ElectronProfileDirValue())
	}
	if err := shim.Install(); err != nil {
		return err
	}
	if held, err := sandbox.LeaseHeld(home); err == nil && held {
		fmt.Fprintln(ch.stdout, "note: a gateway instance is already running; open brings it forward (quit it first to pick up a new `codex-desktop on`)")
	}
	if err := desktopLaunchApp(exe, shim.ElectronProfileDirValue()); err != nil {
		return fmt.Errorf("launch %s: %w", exe, err)
	}
	fmt.Fprintln(ch.stdout, "desktop app launched on the gateway home (engine spawns route through the shim)")
	return nil
}

// displayValue renders an empty registry value readably.
func displayValue(v string) string {
	if strings.TrimSpace(v) == "" {
		return "<absent>"
	}
	return v
}

// desktopAppExe resolves the installed desktop app's real executable
// through the package manifest data Windows exposes via PowerShell. The
// Store wrapper's own launcher drops arguments, so the app directory's
// ChatGPT.exe is preferred (the chatgpt-switcher finding).
func desktopAppExe() (string, error) {
	out, err := exec.Command("powershell", "-NoProfile", "-Command",
		"(Get-AppxPackage OpenAI.Codex).InstallLocation").Output()
	if err != nil {
		return "", fmt.Errorf("locate the desktop app (Get-AppxPackage): %w", err)
	}
	loc := strings.TrimSpace(string(out))
	if loc == "" {
		return "", fmt.Errorf("the Codex desktop app is not installed (Get-AppxPackage OpenAI.Codex returned nothing)")
	}
	for _, candidate := range []string{
		filepath.Join(loc, "app", "ChatGPT.exe"),
		filepath.Join(loc, "ChatGPT.exe"),
	} {
		if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("no ChatGPT.exe under %s", loc)
}

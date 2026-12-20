package main

// The macOS Codex desktop route. The app (ChatGPT.app, bundle id
// com.openai.codex) honours CODEX_CLI_PATH as its engine override and
// passes its environment through to every engine spawn, and it runs a
// second, fully separate instance when started with
// CODEX_ELECTRON_USER_DATA_PATH pointing at its own profile (the app's
// own second-instance launcher does exactly `open -n --env ...`). So on
// macOS nothing global is wired: `codex-desktop open` starts a gateway
// instance whose OWN environment points the engine at the kyacode shim,
// and the user's everyday instance never sees any of it.
//
//   on      build the gateway home for a model with the app's bundled
//           engine (no editor needed) and install the shim
//   open    launch the gateway instance (reinstalling the shim first, so
//           an updated kyacode never leaves a stale engine shim behind)
//   status  report the app, engine, shim, home and running instance
//   off     nothing global to undo; says so and how to discard the home
//
// Everything here is plain Go behind seams, so the Linux and Windows CI
// runners pin it too.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"kyacode/internal/harness"
	"kyacode/internal/shim"
)

// codexDesktopBundleID is the macOS Codex desktop app's identifier (the
// app's display name is ChatGPT).
const codexDesktopBundleID = "com.openai.codex"

// codexDesktopAppCandidates lists where the app may be installed: the
// shim's accepted bundles, so `open` never names an engine the shim
// would refuse. A seam for tests.
var codexDesktopAppCandidates = func() []string { return shim.MacDesktopApps() }

// codexDesktopBundleIDOf reads an app bundle's CFBundleIdentifier. A
// seam for tests.
var codexDesktopBundleIDOf = func(app string) (string, error) {
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-",
		filepath.Join(app, "Contents", "Info.plist")).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// codexDesktopApp finds the installed app and its bundled engine: the
// first candidate whose bundle id is the Codex app's and whose engine
// file exists.
func codexDesktopApp() (app, engine string, err error) {
	var seen []string
	for _, c := range codexDesktopAppCandidates() {
		if fi, err := os.Stat(c); err != nil || !fi.IsDir() {
			continue
		}
		id, err := codexDesktopBundleIDOf(c)
		if err != nil || id != codexDesktopBundleID {
			seen = append(seen, fmt.Sprintf("%s (bundle id %q)", c, id))
			continue
		}
		eng := c + shim.MacDesktopEngineSuffix
		if fi, err := os.Stat(eng); err != nil || !fi.Mode().IsRegular() {
			return "", "", fmt.Errorf("%s has no bundled engine at %s - reinstall or update the app", c, eng)
		}
		return c, eng, nil
	}
	if len(seen) > 0 {
		return "", "", fmt.Errorf("no Codex desktop app (bundle id %s) found; checked %s", codexDesktopBundleID, strings.Join(seen, ", "))
	}
	return "", "", fmt.Errorf("the Codex desktop app is not installed (looked for ChatGPT.app in /Applications and ~/Applications)")
}

// codexDesktopTeamID is OpenAI's Apple developer team, the signer of
// the app's bundled engine (codesign -dv: TeamIdentifier=2DC432GLL2).
const codexDesktopTeamID = "2DC432GLL2"

// codexDesktopVerifyEngine checks the engine's code signature: valid,
// Apple-anchored, signed by OpenAI's team. It runs at `on` and `open`
// (about a second), and only a verified engine is recorded for the
// shim, which hands that one binary the key. A seam for tests.
var codexDesktopVerifyEngine = func(engine string) error {
	req := `=anchor apple generic and certificate leaf[subject.OU] = "` + codexDesktopTeamID + `"`
	out, err := exec.Command("/usr/bin/codesign", "--verify", "-R", req, engine).CombinedOutput()
	if err != nil {
		return fmt.Errorf("the engine %s is not signed by OpenAI (codesign: %s) - reinstall the app", engine, strings.TrimSpace(string(out)))
	}
	return nil
}

// codexDesktopLaunch runs /usr/bin/open with the given arguments. A seam
// for tests.
var codexDesktopLaunch = func(args []string) error {
	out, err := exec.Command("/usr/bin/open", args...).CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

// codexDesktopInstanceRunning reports whether a process carries the
// gateway profile on its command line (the app's own processes repeat
// --user-data-dir=<profile>). A seam for tests.
var codexDesktopInstanceRunning = func(profile string) (bool, error) {
	err := exec.Command("/usr/bin/pgrep", "-f", "--", regexp.QuoteMeta("--user-data-dir="+profile)).Run()
	if err == nil {
		return true, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("pgrep: %w", err)
}

// loginShellCLIPath is what the user's login shell does to
// CODEX_CLI_PATH: set (possibly to the empty string) or left alone, or
// the probe failed.
type loginShellCLIPath struct {
	set   bool
	value string
	// profile is what the shell leaves in KYACODE_DESKTOP_PROFILE (the
	// row the shim's dispatch reads); profileSet false when unexported.
	profile    string
	profileSet bool
	err        error
}

// codexDesktopLoginShellCLIPath replays the app's startup environment
// read exactly: the app runs the account's login shell as
// `-ilc "printf <delim>; command env -0; printf <delim>"` with its own
// environment (where CODEX_CLI_PATH is the shim) plus CODEX_SHELL=1 and
// three oh-my-zsh switches, and copies every EXPORTED variable back
// over its environment. An rc file that exports CODEX_CLI_PATH - even
// as "", even only when CODEX_SHELL is set - would silently take the
// gateway instance off the shim. A seam for tests.
var codexDesktopLoginShellCLIPath = func(launchEnv []string) loginShellCLIPath {
	// One budget for the whole read, as the app has (5 s): when it runs
	// out the app keeps its launch environment, so a probe that times
	// out is a warning here, never a refusal.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var last loginShellCLIPath
	for _, sh := range loginShells() {
		cmd := exec.CommandContext(ctx, sh, "-ilc",
			`printf '\0%s\0' '_SHELL_ENV_DELIMITER_'; command env -0 || exit; printf '\0%s\0' '_SHELL_ENV_DELIMITER_'; exit`)
		cmd.Env = loginShellProbeEnv(os.Environ(), launchEnv)
		out, err := cmd.Output()
		if err != nil {
			last = loginShellCLIPath{err: fmt.Errorf("%s -ilc: %w", sh, err)}
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if r := parseLoginShellEnv(out, sh); r.err == nil {
			return r
		} else {
			last = r
		}
	}
	return last
}

// loginShellProbeEnv is the environment the app's shell read sees: the
// caller's environment with the instance's launch rows laid over it (the
// app runs with them), plus the app's own CODEX_SHELL=1 and oh-my-zsh
// switches.
func loginShellProbeEnv(base, launchEnv []string) []string {
	over := append(append([]string{}, launchEnv...), "CODEX_SHELL=1",
		"DISABLE_AUTO_UPDATE=true", "ZSH_TMUX_AUTOSTARTED=true", "ZSH_TMUX_AUTOSTART=false")
	keys := map[string]bool{}
	for _, kv := range over {
		k, _, _ := strings.Cut(kv, "=")
		keys[k] = true
	}
	env := []string{}
	for _, kv := range base {
		if k, _, _ := strings.Cut(kv, "="); !keys[k] {
			env = append(env, kv)
		}
	}
	return append(env, over...)
}

// loginShells is the app's shell order: the account's shell, then
// /bin/zsh and /bin/bash as fallbacks when it fails.
func loginShells() []string {
	out := []string{accountShell()}
	for _, f := range []string{"/bin/zsh", "/bin/bash"} {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// parseLoginShellEnv reads the NUL-separated `env -0` block between the
// two delimiters (rc files may print anything around them).
func parseLoginShellEnv(out []byte, sh string) loginShellCLIPath {
	const delim = "\x00_SHELL_ENV_DELIMITER_\x00"
	parts := strings.Split(string(out), delim)
	if len(parts) < 3 {
		return loginShellCLIPath{err: fmt.Errorf("%s -ilc printed no environment", sh)}
	}
	var r loginShellCLIPath
	for _, kv := range strings.Split(parts[1], "\x00") {
		if v, ok := strings.CutPrefix(kv, "CODEX_CLI_PATH="); ok {
			r.set, r.value = true, v
		}
		if v, ok := strings.CutPrefix(kv, shim.EnvDesktopProfile+"="); ok {
			r.profileSet, r.profile = true, v
		}
	}
	return r
}

// accountShell is the login shell the app itself prefers: the account's
// registered shell (dscl), then $SHELL, then /bin/zsh.
func accountShell() string {
	if u := os.Getenv("USER"); u != "" {
		if out, err := exec.Command("/usr/bin/dscl", ".", "-read", "/Users/"+u, "UserShell").Output(); err == nil {
			if f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(string(out)), "UserShell:")); len(f) == 1 && filepath.IsAbs(f[0]) {
				return f[0]
			}
		}
	}
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) {
		return sh
	}
	return "/bin/zsh"
}

// codexDesktopLaunchdCLIPath is the launchd session's CODEX_CLI_PATH
// (`launchctl setenv`), which every app started from the Dock or Finder
// inherits - the everyday instance included. A seam for tests.
var codexDesktopLaunchdCLIPath = func() string {
	out, err := exec.Command("/bin/launchctl", "getenv", "CODEX_CLI_PATH").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func cmdDesktopMac(action string, rest []string, ch channels) error {
	if action != "on" && len(rest) > 0 {
		return fmt.Errorf("codex-desktop %s takes no model argument (got %s) - the model belongs to `on`", action, strings.Join(rest, " "))
	}
	switch action {
	case "on":
		model := ""
		if len(rest) == 1 {
			model = strings.TrimSpace(rest[0])
			if model == "" {
				return fmt.Errorf("empty <model> argument")
			}
		}
		return cmdDesktopOnMac(model, ch)
	case "off":
		return cmdDesktopOffMac(ch)
	case "status":
		return cmdDesktopStatusMac(ch)
	case "open":
		return cmdDesktopOpenMac(ch)
	default:
		return fmt.Errorf("unknown codex-desktop action %q (want on, off, status or open)", action)
	}
}

// cmdDesktopOnMac builds the gateway home with the app's bundled engine,
// so the catalog is harvested by the same engine generation the gateway
// instance will run. model may be empty (see desktopModelForBuild).
func cmdDesktopOnMac(model string, ch channels) error {
	app, engine, err := codexDesktopApp()
	if err != nil {
		return err
	}
	verified, err := shim.VerifiedEngine(engine, codexDesktopVerifyEngine)
	if err != nil {
		return err
	}
	ep, err := resolveEndpoint()
	if err != nil {
		return err
	}
	model, err = desktopModelForBuild(ep, model)
	if err != nil {
		return err
	}
	home, version, err := harness.PrepareCodexDesktopHome(ep, model, engine, verified)
	if err != nil {
		return err
	}
	dst, _ := shim.ExePath()
	if version == "" {
		version = "unknown version"
	}
	fmt.Fprintln(ch.stdout, "desktop ready: the gateway home is built for the Codex desktop app")
	fmt.Fprintf(ch.stdout, "  app:    %s\n", app)
	fmt.Fprintf(ch.stdout, "  engine: %s (%s)\n", engine, version)
	fmt.Fprintf(ch.stdout, "  home:   %s (model %s, no key stored there)\n", home, model)
	fmt.Fprintf(ch.stdout, "  shim:   %s\n", dst)
	fmt.Fprintln(ch.stdout, "  nothing global changed: your everyday ChatGPT instance keeps its own engine and sign-in")
	fmt.Fprintln(ch.stdout, "  launch the gateway instance with: kyacode codex-desktop open")
	return nil
}

// cmdDesktopOpenMac launches a separate gateway instance through
// LaunchServices (`open -n`, so the app is its own responsible process
// for privacy prompts) with the environment that selects the shim, the
// dedicated profile and the gateway home.
func cmdDesktopOpenMac(ch channels) error {
	home, err := shim.DesktopHomeDir()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); err != nil {
		return fmt.Errorf("no gateway home yet - run `kyacode codex-desktop on` first")
	}
	if err := requireDesktopHomeCurrent(home); err != nil {
		return err
	}
	app, engine, err := codexDesktopApp()
	if err != nil {
		return err
	}
	profile := shim.ElectronProfileDirValue()
	if profile == "" {
		return fmt.Errorf("cannot resolve the kyacode profile directory")
	}
	// The engine the shim will hand the key: re-verified (the app may
	// have updated since `on`) and recorded in the home.
	verified, err := shim.VerifiedEngine(engine, codexDesktopVerifyEngine)
	if err != nil {
		return err
	}
	if err := shim.SaveDesktopEngine(home, engine, verified); err != nil {
		return err
	}
	// Refresh the shim: it is a copy of this binary, and a kyacode
	// update leaves the old copy behind until something reinstalls it.
	if err := shim.Install(); err != nil {
		return err
	}
	shimExe, err := shim.ExePath()
	if err != nil {
		return err
	}
	launchEnv := []string{
		"CODEX_CLI_PATH=" + shimExe,
		"CODEX_ELECTRON_USER_DATA_PATH=" + profile,
		"CODEX_HOME=" + home,
		shim.EnvDesktopProfile + "=" + profile,
	}
	switch ls := codexDesktopLoginShellCLIPath(launchEnv); {
	case ls.err != nil:
		fmt.Fprintf(ch.stdout, "warning: could not check your login shell for a CODEX_CLI_PATH export (%v); if `kyacode codex-desktop status` shows no gateway engine after launch, look there\n", ls.err)
	case ls.set && ls.value != shimExe:
		return fmt.Errorf("your login shell exports CODEX_CLI_PATH=%q, and the app re-reads the login shell's environment at startup, so the gateway instance would not run through the kyacode shim - remove that export from your shell startup files, then re-run `kyacode codex-desktop open`", ls.value)
	case ls.profileSet && ls.profile != profile:
		return fmt.Errorf("your login shell exports %s=%q, and the app re-reads the login shell's environment at startup, so the shim would not recognise the gateway instance - remove that export from your shell startup files, then re-run `kyacode codex-desktop open`", shim.EnvDesktopProfile, ls.profile)
	}
	running, err := codexDesktopInstanceRunning(profile)
	if err == nil && running {
		fmt.Fprintln(ch.stdout, "note: a gateway instance is already running; open brings it forward (quit it first to pick up a new `codex-desktop on`)")
	}
	args := []string{"-n", "-a", app}
	for _, kv := range launchEnv {
		args = append(args, "--env", kv)
	}
	args = append(args, "--args", "--user-data-dir="+profile)
	if err := codexDesktopLaunch(args); err != nil {
		return fmt.Errorf("launch %s: %w", app, err)
	}
	fmt.Fprintln(ch.stdout, "desktop gateway instance launched (a second ChatGPT window/Dock icon; its engine spawns route through the kyacode shim)")
	fmt.Fprintf(ch.stdout, "  profile: %s (separate from your everyday instance)\n", profile)
	fmt.Fprintln(ch.stdout, "  no ChatGPT sign-in is needed there: the gateway key is injected per engine spawn")
	return nil
}

// cmdDesktopStatusMac reports every fact the macOS route depends on.
func cmdDesktopStatusMac(ch channels) error {
	if app, engine, err := codexDesktopApp(); err != nil {
		fmt.Fprintf(ch.stdout, "app:      %v\n", err)
	} else {
		fmt.Fprintf(ch.stdout, "app:      %s\n", app)
		fmt.Fprintf(ch.stdout, "engine:   %s\n", engine)
	}
	if dst, err := shim.ExePath(); err == nil {
		if _, err := os.Stat(dst); err == nil {
			fmt.Fprintf(ch.stdout, "shim:     installed at %s\n", dst)
		} else {
			fmt.Fprintln(ch.stdout, "shim:     missing (run `kyacode codex-desktop on`)")
		}
	}
	if home, err := shim.DesktopHomeDir(); err == nil {
		if _, err := os.Stat(filepath.Join(home, "config.toml")); err == nil {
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
		} else {
			fmt.Fprintln(ch.stdout, "home:     missing (run `kyacode codex-desktop on`)")
		}
	}
	profile := shim.ElectronProfileDirValue()
	if running, err := codexDesktopInstanceRunning(profile); err != nil {
		fmt.Fprintf(ch.stdout, "instance: unknown (%v)\n", err)
	} else if running {
		fmt.Fprintf(ch.stdout, "instance: a gateway instance is running (profile %s)\n", profile)
	} else {
		fmt.Fprintln(ch.stdout, "instance: not running (launch with `kyacode codex-desktop open`)")
	}
	if v := codexDesktopLaunchdCLIPath(); v != "" {
		fmt.Fprintf(ch.stdout, "launchd:  CODEX_CLI_PATH=%s is set for every app (launchctl setenv) - kyacode never sets it; your everyday instance runs that engine\n", v)
	}
	return nil
}

// cmdDesktopOffMac: the macOS route keeps no global state, so there is
// nothing to unwire.
func cmdDesktopOffMac(ch channels) error {
	fmt.Fprintln(ch.stdout, "nothing to unwire on macOS: kyacode changes no global setting, and the gateway exists only in instances `kyacode codex-desktop open` starts")
	if running, err := codexDesktopInstanceRunning(shim.ElectronProfileDirValue()); err == nil && running {
		fmt.Fprintln(ch.stdout, "  a gateway instance is running now - quit it (ChatGPT > Quit in that window) to stop using the gateway")
	}
	if home, err := shim.DesktopHomeDir(); err == nil {
		fmt.Fprintf(ch.stdout, "  the desktop gateway home stays at %s and its profile at %s (both used by the desktop route alone); delete them, with the instance quit, to discard their state\n", home, shim.ElectronProfileDirValue())
	}
	return nil
}

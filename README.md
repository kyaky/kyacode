<!-- The release badge in the centred header below is static and updated by
     hand (README churn must not trigger release cycles); `kyacode version`
     is the authoritative check for an installed binary's version. -->
<p align="center">
  <img src="https://img.shields.io/badge/release-v0.1.7-2ea44f?style=flat-square" alt="release v0.1.7">
  <img src="https://img.shields.io/badge/OpenAI-Compatible-412991?style=flat-square&logo=openai&logoColor=white" alt="OpenAI Compatible">
  <img src="https://img.shields.io/badge/Anthropic-Compatible-191919?style=flat-square&logo=anthropic&logoColor=D97757" alt="Anthropic Compatible">
  <img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27">
  <img src="https://img.shields.io/badge/license-Apache--2.0-blue?style=flat-square" alt="License">
  <br><br>
  <a href="https://buymeacoffee.com/kyaky" target="_blank"><img src="https://cdn.buymeacoffee.com/buttons/v2/default-yellow.png" alt="Buy Me A Coffee" style="height: 60px !important;width: 217px !important;"></a>
</p>

<p align="center">
  <img src="assets/banner.png" alt="kyacode banner: one key-bearing gateway hub wiring eleven terminal harnesses" width="100%">
</p>

# kyacode

Model traffic goes to the gateway you configure. kyacode wires eleven coding
harnesses (Claude Code, Codex, opencode, Qwen Code and seven more) to
OpenAI-compatible and Anthropic-compatible inference gateways. A gateway you
host or place inside your perimeter can keep prompts, completions and
spawn-time wiring inside that perimeter. Third-party gateways follow their
own data-governance and billing terms. kyacode adds no metering or billing
of its own.

A single cgo-free Go binary takes your gateway key (stored locally), installs
in one line on macOS, Linux and Windows, and injects the wiring (environment
variables and throwaway config files) at spawn time, so your real harness
configuration is never touched. Data sovereignty is a property of the setup,
not a policy promise.

## Contents

- [Requirements](#requirements)
- [Installing the binary](#installing-the-binary) (one-liners, version pinning, updating, removing, verify)
- [Quick start](#quick-start)
- [Commands](#commands)
- [Harness wiring](#harness-wiring) (including 1M context with Claude Code)
- [Storage and security boundaries](#storage-and-security-boundaries)
- [Troubleshooting](#troubleshooting)
- [Fallback: fetch from the GitHub release](#fallback-fetch-from-the-github-release)
- [Build from source](#build-from-source)
- [Repository layout](#repository-layout)
- [Provenance](#provenance)
- [Acknowledgements](#acknowledgements)
- [Issues and security](#issues-and-security)
- [License](#license)

## Requirements

- One supported harness. A missing harness is auto-installed on first
  `launch` where an official installer exists: claude uses its own install
  script, opencode uses its own install script on POSIX and npm on Windows,
  and the rest of the installable set installs via `npm install -g` (so
  Node.js/npm must be on `PATH`); see [Commands](#commands).
- A valid KYA gateway key (issued with your gateway deployment).

## Installing the binary

One line per platform. POSIX shells (macOS, Linux):

```bash
curl -fsSL https://kyaky.ai/kyacode/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://kyaky.ai/kyacode/install.ps1 | iex
```

Shipped builds: macOS and Linux in x86_64 and arm64; Windows in x86_64 only
(the installer refuses Windows-on-ARM).

From cmd.exe, run: `powershell -NoProfile -Command "irm https://kyaky.ai/kyacode/install.ps1 | iex"`.
Pasting the POSIX one-liner into Git Bash on Windows refuses by design and
prints the Windows command. Both URLs are the canonical script forms served
by the KYA inference host; there is no redirect layer to keep alive.

Every platform installs the same command: plain `kyacode` (`kyacode.exe` on
Windows). The binary lands in `%LOCALAPPDATA%\Programs\kyacode` on Windows
with the user PATH registered, and in `~/.local/bin` on POSIX, with a
paste-ready `export PATH=...` hint printed if that directory is not on
`PATH`. The installer never elevates, never prompts, and never touches rc
files. The POSIX installer refuses to run as root (it installs into your own
home) and needs `curl` on `PATH`. Scripted installs: `KYACODE_INSTALL_DIR`
relocates the install directory on both platforms, and setting
`KYACODE_SKIP_PATH_PERSIST` skips the Windows user-PATH registration.

Pin a version with `KYA_VERSION` or a positional argument:

```bash
curl -fsSL https://kyaky.ai/kyacode/install.sh | KYA_VERSION=v0.1.0 sh
curl -fsSL https://kyaky.ai/kyacode/install.sh | sh -s v0.1.0
```

(The intuitive `KYA_VERSION=v0.1.0 curl ... | sh` does nothing: the prefix
binds the variable to `curl` only, and `sh` never sees it.)

On Windows, the piped `irm | iex` run cannot take arguments, so pin that
form by setting `KYA_VERSION` in the environment first; a downloaded copy
of `install.ps1` (saved to a file and run) also takes `-Target vX.Y.Z`.

Every install downloads the binary and its `.sha256` sidecar, verifies
before replacing, and refuses, leaving the working binary intact, on any
download or checksum failure. The one failure where `sh` receives an empty
script and the pipeline still exits 0 with nothing installed is covered in
[Troubleshooting](#troubleshooting).

### Updating

```bash
kyacode update
```

`update` reads the version marker (`https://kyaky.ai/kyacode/latest`)
and, when it names a release newer than the running build, downloads that
release's binary for your platform and its `.sha256` sidecar from the
release's own directory, verifies the checksum, checks that the new binary
runs and reports the expected version, then swaps it in place of the
running one (the real file behind a symlinked install). A failed download,
checksum or version check leaves the installed binary as it was, and two
updates of the same install never run at once. The new binary keeps the
old one's permission bits, owner and group; access-control entries set on
the file itself are not carried over (the same as re-running the
installer). A build from source (`v0.0.0-dev`) cannot update itself;
install a release first.

On Windows a running `kyacode.exe` cannot be overwritten, so `update`
renames it to `kyacode.exe.kyacode-update-old`, moves the new binary in,
and puts the old one back if that fails; the next `update` deletes the
renamed copy. If the process is killed between those two renames, or
both the placement and the restore fail (the error says so), `kyacode.exe`
is missing: rename `kyacode.exe.kyacode-update-old` back to `kyacode.exe`,
or rerun the installer. Close other running kyacode instances before
updating if Windows reports the file in use.

Re-running the install one-liner also works: it overwrites the installed
binary in place, and the `latest` assets in the dist directory are always
the newest build. A pinned `KYA_VERSION` install is equally repeatable.

### Removing kyacode

Run `kyacode unauth` to remove the stored key. Delete the binary
(`~/.local/bin/kyacode` on POSIX, `%LOCALAPPDATA%\Programs\kyacode` on
Windows, plus the user-PATH entry if you want it gone) and remove
`~/.kyacode` for the leftover `config.json`. A scripted install honours
`KYACODE_INSTALL_DIR`, so if you set it, delete the binary from that
directory instead of the defaults above. Per-launch sandboxes are
cleaned on exit and swept by `kyacode status`, so they need no action.

### Verify the install

Either route, verify what you ended up running:

```bash
kyacode version
```

A tagged-release install prints its semver (stamped at build time); a build
from source prints `v0.0.0-dev` and says so.

## Quick start

> [!NOTE]
> These commands assume `kyacode` is already on `PATH`; if it is not, start
> with [Installing the binary](#installing-the-binary). If your key comes
> from your own gateway deployment, run `kyacode gateway <url>` first: the
> default base is the maintainer's own instance, and `doctor` would
> otherwise send your key there.

```bash
kyacode auth                            # paste your gateway key (stored 0600 on unix)
kyacode doctor                          # pre-flight: five gateway probes
kyacode launch claude qwen3.8-27b-nvfp4
```

The gateway key comes with your gateway deployment; kyacode itself does not
issue keys.

Model ids are gateway-specific: run `kyacode models` to list yours. Note
that `kyacode models` lists every id in the gateway's OpenAI-shaped list
(Claude aliases, which only its Anthropic-shaped list carries, are not
among them), including
embedding, rerank and speech families no harness can chat with. Only the
codex catalog filters those out (a name heuristic; the model you pass
explicitly is never overridden); the other catalog carriers list every
served id, so pass a chat model id.

The default gateway base is the maintainer's own instance (`https://kyaky.ai`,
not a public service; it needs a key like any other). Point kyacode at any
OpenAI-compatible and Anthropic-compatible gateway with
`kyacode gateway <url>`, or print the current setting with bare
`kyacode gateway`.

Pointing kyacode at your own instance? The routes kyacode can use are:
`POST /v1/messages` (Anthropic shape), `POST /v1/chat/completions` and
`POST /v1/responses` (OpenAI shapes), and `GET /v1/models` returning an
OpenAI-style `{"data":[{"id":...}]}` list. `kyacode doctor` checks a
candidate base URL against all of them in one run. A base serving a subset
still runs the harnesses whose wiring needs only those routes (qwen, cline
and hermes speak one OpenAI route and fetch no catalog). Every call carries
the same key as a `Bearer` `Authorization` header, and a 3xx answer is
refused outright (a redirect hop would carry the key). A trailing `/v1` on
a pasted URL is accepted and stripped; the stored form is canonically
without it.

## Commands

| command                                          | purpose                                                                                           |
|--------------------------------------------------|---------------------------------------------------------------------------------------------------|
| `kyacode auth`                                   | store your gateway key (hidden prompt on a tty; `--stdin` forces the raw read; mode 0600 on unix) |
| `kyacode unauth`                                 | remove the stored key                                                                             |
| `kyacode gateway [url]`                          | show or set the gateway base URL (`https://` required; see `KYA_GATEWAY_INSECURE`)                |
| `kyacode doctor`                                 | pre-flight: five probes (three entry protocols, a warning-level beta-header check, and the model listing) |
| `kyacode status`                                 | key / gateway / harness overview; runs the orphan sweep                                           |
| `kyacode models`                                 | list gateway models (10s timeout)                                                                 |
| `kyacode launch <harness> [model] [-- extra args...]` | spawn a harness against the gateway                                                          |
| `kyacode codex-desktop on [model]\|off\|status\|open` | wire, unwire, inspect or launch the Codex (ChatGPT) desktop app on the gateway (experimental; `on` builds the desktop home and takes an optional model pin; named `desktop` before v0.5.0) |
| `kyacode claude-desktop on\|off\|status\|open`   | wire, unwire, inspect or launch the Claude desktop app on the gateway (experimental)              |
| `kyacode claude-desktop-cred`                    | internal: prints the gateway token for the desktop credential helper                              |
| `kyacode version`                                | print the build's version (tagged releases stamp semver)                                          |
| `kyacode update`                                 | update to the latest published release (checksum-verified, swapped in place)                      |
| `kyacode help`                                   | usage (`-h` / `--help`)                                                                           |

Extra args after `--` are passed through verbatim to the harness:

```bash
kyacode launch claude <model> -- --continue
```

Before `--`, the first argument is taken as the model only when it does not
start with `-`; a leading flag sends all remaining pre-`--` arguments to
the harness as passthrough. The refusal applies only when a model argument
is present: any other extra argument before `--` is refused, because
harness flags belong after `--`. The
single-model harnesses (see [Harness wiring](#harness-wiring)) refuse a
launch with no model at all:
`<harness> requires a model: kyacode launch <harness> <model> [-- extra args...]`

A missing harness is auto-installed through its official installer, after a
`y/N` confirmation, except `hermes`, `openclaw` and `qwen`, which you must
install yourself.

The eleven harnesses:

| name     | product                      | install channel                                            |
|----------|------------------------------|------------------------------------------------------------|
| claude   | Anthropic Claude Code        | official installer (claude.ai script / PowerShell)         |
| opencode | opencode                     | official installer (curl on POSIX, npm on Windows)         |
| codex    | OpenAI Codex CLI             | `npm i -g @openai/codex`                                   |
| cline    | Cline                        | `npm i -g cline`                                           |
| droid    | Droid (Factory)              | `npm i -g droid`                                           |
| dsh      | DeepSeek Harness             | `npm i -g @deepseek-ai/dsh`                                |
| omp      | Oh My Pi                     | `npm i -g oh-my-pi`                                        |
| pi       | Pi coding agent              | `npm i -g @earendil-works/pi-coding-agent`                 |
| qwen     | Qwen Code CLI                | manual (see the Qwen Code project)                         |
| hermes   | Hermes (Nous Research)       | manual (see the upstream project)                          |
| openclaw | OpenClaw                     | manual (see the upstream project)                          |

### Exit codes

| exit | meaning                                                                                                                                               |
|------|-------------------------------------------------------------------------------------------------------------------------------------------------------|
| `0`  | the subcommand succeeded                                                                                                                              |
| `1`  | any failed subcommand: refused command shape (extra/unexpected arguments), key/gateway problems, redirect refusals, failed pre-flight, failed launch  |
| `2`  | unknown subcommand or no subcommand at all (usage-shaped misuse)                                                                                      |

Integrations that only need success/failure can treat everything non-zero as
failure; `2` additionally tells you the invocation itself was malformed.

An interrupted launch also exits 1 once the escalation windows expire
(stderr banner `interrupt: forcing exit`, with no further `error:` line); a
child that finished cleanly during the interrupt grace still exits 0.

### Environment variables

The environment variables kyacode itself reads (`KYA_API_KEY`, which kyacode
exports into harness sandboxes, is covered under [Harness wiring](#harness-wiring)):

| variable               | effect                                                                |
|------------------------|-----------------------------------------------------------------------|
| `KYA_GATEWAY`          | override the gateway base URL (wins over config.json)                 |
| `KYA_GATEWAY_INSECURE` | a value with non-whitespace content allows plaintext `http://` to loopback hosts only     |
| `KYACODE_ASSET_SOURCE` | the asset source `kyacode update` reads instead of `https://kyaky.ai/kyacode` (`https://`, or `http://` to a loopback host; no credentials) |

## Harness wiring

Wiring is injected at spawn time: into the launched process tree, or into a
throwaway sandbox that your normal harness sessions never read. Rows marked
**yes** are materialised in a per-launch directory
`~/.kyacode/<harness>-<pid>-<random>/` (0700) that is removed when the launch
returns, including on Ctrl-C/SIGTERM/SIGHUP. The first three harnesses are
pure env injection (they leave no file behind), so they are listed first.

The one persistent exception is codex-gui: its home is the fixed directory
`~/.kyacode/codex-gui/` (0700), which survives every launch because the
editor's app-server outlives them. It holds no key (the gateway key rides the
engine shim's spawn-time environment only), so persistence is state on disk,
not a credential at rest, and the orphan sweep can never match its fixed name.

| harness  | wiring                                                 | persisted? |
|----------|--------------------------------------------------------|------------|
| claude   | env: `ANTHROPIC_BASE_URL` + `ANTHROPIC_AUTH_TOKEN`      | no         |
| opencode | env: `OPENCODE_CONFIG_CONTENT` (inline JSON)            | no         |
| qwen     | env: `OPENAI_BASE_URL` + `OPENAI_API_KEY` + `OPENAI_MODEL` | no      |
| codex    | sandbox: `CODEX_HOME` (`config.toml` + `auth.json`, plus `models.json` when the catalog renders) | yes        |
| codex-gui | sandbox: `CODEX_HOME` (`config.toml`, plus `models.json` when the catalog renders; no `auth.json`) | yes   |
| cline    | sandbox: `CLINE_DATA_DIR` (`providers.json`)            | yes        |
| droid    | sandbox: HOME (`.factory/settings.json`)                | yes        |
| pi       | sandbox: HOME (`.pi/agent/models.json`)                 | yes        |
| openclaw | sandbox: HOME (`.openclaw/openclaw.json`)               | yes        |
| hermes   | sandbox: `HERMES_HOME` (`config.yaml`)                  | yes        |
| omp      | sandbox: `PI_CODING_AGENT_DIR` (`models.yml`)           | yes        |
| dsh      | sandbox: settings.yaml + patch (key by env reference)   | yes        |

Five sandbox rows (codex, droid, dsh, openclaw and pi) additionally export
`KYA_API_KEY`; the harness config files either reference it (codex
`env_key`, dsh `apiKeyEnv`) or carry a copy.
Rows that replace `HOME` (droid, openclaw and pi) redirect all of the
harness's runtime state (sessions, caches) into the sandbox, which is
discarded when the launch ends.

codex, codex-gui, droid, dsh, omp, openclaw, opencode and pi fetch
the gateway's full model catalog at launch, so the harness's own picker can
select among gateway models. droid, dsh, omp, openclaw, opencode and pi list
every served id; codex and codex-gui list the chat-capable ids when their
catalogs render. claude fetches no catalog: its session default, its /model
picker (the four alias slots and the Default row), the legacy small-model
channel and the subagent default are all pinned to the model you typed at
launch, so no call channel can name a model the session is not already
running, however the gateway's catalog or your shell env changes afterwards.

A model you pass becomes the default;
with no model given, droid, dsh, omp, openclaw and pi pin the first real
id of a fetched catalog as the default
(codex, codex-gui and opencode never write a default: codex and codex-gui
refuse a model-less launch outright, so the typed model rides
the spawn-time wiring, and opencode's own picker decides at startup, a choice
deliberately held until its boot behaviour is re-verified).
If the catalog is unavailable (a transient gateway outage) and no model was
passed, no default is written anywhere and the catalog degrades to the
`kya-model` placeholder row; what each harness then does at startup is its
own fallback behaviour.

omp, openclaw, opencode and pi take a BARE model id: they scope it
themselves with the kya/ provider prefix, so a provider-scoped argument is
refused at launch. The remaining harnesses wire the model their own way:
droid takes a bare id on the command line (its CLI refuses scoped
custom-model ids), dsh carries it in the sandbox config, and claude, cline,
codex, codex-gui, hermes and qwen take the typed model as their single entry
model. Check `kyacode models` for the current list.

### Codex GUI (IDE extension)

`kyacode launch codex-gui <model>` drives the official Codex IDE extension
(VS Code, Cursor, Windsurf) against the gateway with the same no-pollution
guarantee as the CLI harnesses: the extension's engine runs under a
persistent isolated home at `~/.kyacode/codex-gui/` and nothing is ever
written to `~/.codex`.

The first run: kyacode confirms installing the extension (`code
--install-extension openai.chatgpt`), installs an engine shim (a second
copy of the kyacode binary, named `codex(.exe)`, under
`~/.kyacode/shim/`), materialises the home (config.toml plus the model
catalog; there is no auth.json, the key never rests in the home), and
prints the one-time editor setting:

```
"chatgpt.cliExecutable": "<path to the shim>"
```

Save that setting (it is application-scoped), keep the Codex setting
"Run in WSL" OFF (a Windows-side `CODEX_HOME` does not reach a WSL-spawned
engine), and re-run the launch. From then on, every `kyacode launch
codex-gui <model>` regenerates the home's wiring and opens a new window on
the current directory; the extension's model picker lists the gateway's
chat-capable models.

The engine runs as `codex app-server` inside the editor and keeps running
after the launch returns. Two consequences:

- One live server per home: a second window's engine is refused with a
  recovery instruction (close the Codex panel or run `Developer: Reload
  Window` first). A launch while a server is live refuses the same way,
  because the wiring is only read at server startup: re-run the launch
  after the reload to apply new wiring.
- The key is read from `~/.kyacode/token` at every engine spawn, so
  `kyacode auth` and `kyacode unauth` take effect on the next spawn
  without touching the editor.

To return the extension to vanilla codex, remove the shim's enable flag
(`~/.kyacode/shim/enabled`): the shim then passes every spawn through to
the recorded (or PATH) codex with the environment unchanged, and you can
clear the setting.

### Codex GUI (desktop app, experimental)

The ChatGPT desktop app's Codex view can run on the gateway too. The
mechanism is different from the extension's: MSIX activation rebuilds the
app's process environment from the registry, so the only channel that
reaches the host's backend selection is a registry variable,
`CODEX_CLI_PATH`, pointing at the same engine shim. On Windows `kyacode
codex-desktop on [model]` builds the desktop app's own gateway home
(`~/.kyacode/codex-desktop`, apart from the editor's `codex-gui` home)
from the current gateway and auth, records the app's managed engine
(`%LOCALAPPDATA%\OpenAI\Codex\bin\<id>\codex.exe`), and writes
`CODEX_CLI_PATH` (refusing to overwrite a foreign value, recording the
prior state for an exact restore). `kyacode codex-desktop off` unwinds the
registry value, and `kyacode codex-desktop status` reports every layer,
including whether the home's persisted gateway matches the configured one.
Run `kyacode codex-desktop on` without a model to refresh: it keeps the
current home's model when the gateway still serves it, otherwise picks the
first chat model from the gateway list; pass a model to pin one explicitly.

The gateway URL, model and model catalog are baked into the home when
`on` builds it. After changing the gateway (or to change the model), quit
any gateway instance and re-run `kyacode codex-desktop on [model]`; `on`
refuses while a gateway instance holds the home's lease, and `open` refuses
a home built for a different gateway (and refuses while a gateway desktop
instance is still running, since Electron would only bring the old process
forward) instead of routing silently to the old one. Quit the gateway
window fully, including any tray/background process, before reopening. The
rebuild replaces the managed keys and the
`[model_providers.kya]` table and keeps the app's own config.toml
sections. Homes created before this dedicated desktop home existed (which
shared the editor's `codex-gui` home) are not reused; quit any gateway
instance left running by the old route, then run `on` once after
upgrading. The stale check compares the home with the gateway resolved from
`~/.kyacode/config.json` plus any `KYA_GATEWAY` override current at `open`
time, so keep an override set for both `on` and `open` or persist the
gateway with `kyacode gateway <url>`.

The shim decides at spawn time what a desktop spawn means, by walking its
ancestor chain:

| spawned by | command line marker | engine behaviour |
|---|---|---|
| gateway instance (via `kyacode codex-desktop open`) | the dedicated profile dir (`~/.kyacode/codex-gui-electron`) | gateway wiring: the desktop home (`~/.kyacode/codex-desktop`), the key from `~/.kyacode/token`, one live engine per home |
| your everyday desktop instance | no marker | vanilla passthrough to the desktop's own managed runtime, environment untouched |
| (cloud `exec-server` spawns) | gateway instance only | refused with a note: cloud environments are unavailable in gateway mode |

`kyacode codex-desktop open` launches a gateway instance on the dedicated
electron profile, so it can run side by side with your everyday signed-in
app. The everyday instance keeps its ChatGPT sign-in and its real
`~/.codex` wiring byte-for-byte; mixing the two is what the shim's
discrimination prevents (a signed-in instance pointed at the key-free
gateway home stalls on its account load).

Known boundaries: the desktop's computer-use/browser helper hard-codes
the real `~/.codex` path into its own plugin configuration (the main
reasoning chain stays isolated; the helper's writes are not); the desktop
cloud environments never engage in gateway mode; and the desktop's
ChatGPT-account features (memory, usage page) are absent there by design.

#### On macOS

The macOS app (ChatGPT.app, bundle id `com.openai.codex`) needs no global
wiring. Nothing like the registry variable exists there: the app reads
`CODEX_CLI_PATH` from its own environment, so `kyacode codex-desktop open`
starts a separate instance (`open -n`) whose environment alone points its
engine at the shim, on its own profile (`~/.kyacode/codex-gui-electron`)
and its own gateway home (`~/.kyacode/codex-desktop`, apart from the
editor's `codex-gui` home). Your everyday ChatGPT instance never sees any of
it, so there is no vanilla passthrough and nothing to unwind.

```sh
kyacode codex-desktop on                 # build/refresh the gateway home
kyacode codex-desktop on glm-5.3-flash   # ... with an explicit model pin
kyacode codex-desktop open               # launch the gateway instance
```

- `on [model]` builds the gateway home with the app's own bundled engine
  (the catalog is harvested by the same engine generation the instance
  runs), so no editor is needed. Without a model it keeps the current
  home's model when still served, else picks the first chat gateway model.
  Re-run it to change the model or follow a gateway change; it refuses
  while the gateway instance runs.
- `open` refuses a stale home (run `on` to rebuild it), re-checks
  the app's signed engine and records it, refreshes the shim (a `kyacode
  update` never leaves an old copy behind), and refuses if your login
  shell exports `CODEX_CLI_PATH` (even as an empty value): the app
  re-reads the login shell's environment at startup, and that export would
  take the instance off the shim.
- The key goes to one binary only: the engine inside ChatGPT.app in
  `/Applications` or `~/Applications`, which `on` and `open` check is
  signed by OpenAI and record in the desktop home. The shim reads that
  record (never the environment) and re-checks the path at each spawn.
- `status` reports the app, its engine, the shim, the home, whether a
  gateway instance runs, and a `launchctl setenv CODEX_CLI_PATH` if one is
  set (kyacode never sets one).
- `off` has nothing global to undo; quit the gateway instance to stop
  using the gateway. The desktop home and profile belong to this route
  alone, so deleting them (with the instance quit) discards only its
  state.

The gateway instance shows as a second ChatGPT icon in the Dock. It needs
no ChatGPT sign-in: the shim injects the key into each engine spawn.

### Claude desktop (experimental)

The Claude Desktop app's Code tab runs on the gateway through the app's
own third-party-inference (3P) configuration. The mechanism is pure
configuration: `kyacode claude-desktop on` writes two files under
`%LOCALAPPDATA%\Claude-3p\configLibrary` on Windows (the app's own
managed store, excluded from MSIX virtualization in the app's manifest)
or `~/Library/Application Support/Claude-3p/configLibrary` on macOS, and
the app reads them at its next launch. Nothing is written to `~/.claude` or to
the real Claude profile.

The credential never rests in the config: the app invokes this kyacode
binary as its credential helper, and `kyacode claude-desktop-cred`
prints the token from `~/.kyacode/token` at call time, so `kyacode
auth` and `kyacode unauth` take effect on the helper's next call.

The app only accepts gateway model ids that look like Anthropic models,
so an id such as `glm-5.3-flash` or `qwen3.8-27b` is refused. `on` reads
the gateway's Anthropic-shaped model list: when the gateway lists Claude
aliases (entries carrying `served_model`, e.g.
`anthropic/claude-rts-5.3-flash` serving `glm-5.3-flash`), each aliased
model's row sends the alias and shows the real model as its label, and a
real id that an alias already serves is left out. Chat ids without an
alias keep their own id; the app hides any of those that do not look
like Anthropic models, and `on` says how many rows are in that position
(a gateway without aliases publishes its chat ids as before).

The app's default is the first configured row it accepts. Pass an
optional model to `on` to put that row first: `kyacode claude-desktop on
<model>`, naming either the alias or the real model behind it (a row the
app hides cannot become its default, so pin an alias row). Without it the
first row is the alphabetically first chat model the gateway serves. The
rest of the chat catalog still lists either way, because the picker's
rows are your choices, not defaults.

`kyacode claude-desktop open` launches the app (quit any running
instance first: 3P applies at launch; on macOS `open` refuses while
Claude runs, because bringing a running app forward would silently keep
it first-party); `claude-desktop off` removes the
two files and the app returns to its sign-in screen. If the in-app
configuration window writes its own configuration afterwards, `status`
reports the takeover and `on` refuses until it is removed.

One trade-off to know before `on`: Claude's 3P mode is app-wide. The
claude.ai sign-in is bypassed, chat runs on the gateway models too
(the profile keeps the Chat tab alive for that), and cloud environments
plus Computer Use are unavailable. The gateway models appear in the
picker with effort up to high; context-window assumptions follow the
mapped Claude model in this first version.

On macOS the 3P profile is separate from the first-party one
(`Claude-3p` beside `Claude` in Application Support), so `off` brings
your claude.ai sign-in back. `status` also flags the two things that can
veto the configuration there: a claude.ai choice made in the app's own
chooser (`deploymentMode` "1p", which `open` also reports instead of
claiming gateway mode), and an MDM-managed preference file under
`/Library/Managed Preferences`, whose managed settings replace the local
configuration. kyacode edits the app's `_meta.json` index in place:
other configurations, an enterprise hybrid pointer and keys it does not
know all survive `on` and `off`, and a hybrid pointer makes `on` refuse.
Ownership follows the configuration ids kyacode created (recorded in
`~/.kyacode/claude-desktop-owned.json`), never the display name, so a
copy you make in the app and call "kyacode gateway" stays yours. If the
app saves the index while kyacode is editing it, kyacode writes nothing
and asks you to re-run. That check cannot see a save the app started
before kyacode and finishes after it, so do not save in the app's
configuration window while `claude-desktop on` or `off` runs: the app
would write back its older index (re-running `on` repairs it).
Keep the kyacode binary outside `~/Desktop`, `~/Documents` and
`~/Downloads`: the app runs the credential helper as its own process, and
macOS privacy protection can block a helper there (`on` warns).

### 1M context with Claude Code

Claude Code sizes a model's context window from the **model id string**, so
a gateway alias needs a hint (verified on Claude Code 2.1.261). The rules:

| model id as passed to `kyacode launch`                 | window Claude Code assumes                        |
|--------------------------------------------------------|---------------------------------------------------|
| contains `[1m]`                                        | 1,000,000                                         |
| unresolvable, no `[1m]`, does not start with `claude-` | 200,000                                           |
| starts with `claude-`, no `[1m]`                       | Claude Code's own native resolution (not measured here) |

For the third row and any other unmeasured id, check the assumed window
in-session with `/context`.

So pass the suffix through: it is Claude Code's own convention, **stripped
before the request leaves for the provider**. The gateway never needs a
model literally named `glm-5.3-flash-nvfp4[1m]`:

```bash
kyacode launch claude 'glm-5.3-flash-nvfp4[1m]'
```

Two caveats:

- The suffix is read per variable: the `opus`/`sonnet` aliases and `--model`
  are each read on their own. kyacode pins every alias slot to the model you
  typed, suffix included, so the assumption holds on every row it wires.
- Claude Code only *assumes* the window. The model must actually serve it
  (`--max-model-len` on the inference side), otherwise a long prompt fails
  with a prompt-too-long error rather than compacting.

Compaction needs the same kind of hint, and gets less of one: on a `[1m]` id
Claude Code runs no threshold auto-compact at all and defers to the gateway
rejecting an over-limit request (verified on Claude Code 2.1.302). A long
session therefore grows right up to the window before anything happens, and
`/compact` itself re-sends the whole conversation, so a session already past
the limit recovers only through Claude Code's own shrink-and-retry, which
keys on the gateway's error wording. Prevent it instead: run
`/autocompact 800000` once in a session on the model. It is saved under the
model's base name in Claude Code's per-model settings (the `[1m]` spelling
matches), is capped at the window Claude Code assumes for the model, and
applies to every later session; the threshold lands about 33,000 tokens
below the configured value, so against a serving limit of 1,048,576 tokens
the compaction request (full history plus a 32,000-token summary budget)
fits with room to spare, and 800,000 keeps a wide margin for the estimate
error. For other setups keep the value at roughly three quarters of the
enforced context limit. Two alternatives:

- `CLAUDE_CODE_AUTO_COMPACT_WINDOW=800000` in the environment behaves the
  same and is capped the same way, but it is process-global: it overrides
  per-model `/autocompact` settings in every session launched from that
  shell, so prefer `/autocompact` on mixed-window setups.
- `CLAUDE_CODE_MAX_CONTEXT_TOKENS` does nothing on its own for a `[1m]` id
  (the `[1m]` handling precedes it).

With a window set, the status line switches from "% context used" to a
"% until auto-compact" countdown; that is the expected form.

`[1m]` is Claude Code only; it means nothing to Codex, opencode, Qwen Code
or the other harnesses. To raise Qwen Code's window, set
`generationConfig.contextWindowSize` on the model's `modelProviders` entry
in `~/.qwen/settings.json`.

## Storage and security boundaries

| location                               | mode | lifetime            |
|----------------------------------------|------|---------------------|
| `~/.kyacode/token`                     | 0600 | until `unauth`      |
| `~/.kyacode/config.json`               | 0600 | manual              |
| `~/.kyacode/<harness>-<pid>-<random>/` | 0700 | per launch          |
| child process env (env rows)           | n/a  | dies with the child |

On Windows, `~` above is your user profile: the store lives at
`%USERPROFILE%\.kyacode`.

- `token` is written through an exclusive temp file created at 0600 (a umask
  can only strip bits from that, never add them back) and chmod'd 0600 on
  the open handle before the rename, so the key is never briefly
  world-readable. The 0600 is a unix guarantee: on Windows Go's `os.Chmod`
  maps the mode to the read-only attribute only, and NTFS ACLs govern access.
- `config.json` is written 0600 and re-chmod'd 0600 on every save, so even a
  pre-existing lax-mode file is tightened rather than tolerated. Same unix
  scoping as the token above.
- The sandbox root's `0700` is a unix guarantee like the modes above; on
  Windows, NTFS ACLs govern access.
- `kyacode status` shows only a short preview of the stored key (first 3 and
  last 4 characters; keys shorter than 16 characters show no preview at
  all), never the full value.
- `kyacode models` sends the key nowhere when the stored gateway cannot be
  read or validated (a config parse error, a file-shaped `~/.kyacode`, an
  invalid `KYA_GATEWAY` override): the fetch fails instead of silently
  falling back to the default gateway.
- Wiring is inherited by grandchildren of the harness (accepted cost of the
  no-proxy design: the harness talks straight to the gateway, with nothing
  local in between).
- Nothing personal belongs under `~/.kyacode`. The orphan sweep removes any
  directory matching the sandbox shape `<harness>-<pid>-<random>` (older
  than 24 h), so user-named directories sharing a harness prefix
  (`codex-archive`, `pi-notes`) are never touched, but keep personal data
  out of this tree anyway. The age bound is the only guard: there is
  deliberately no PID-liveness check, and sandbox mtimes are written once at
  build time and never refresh, so a single launch running longer than 24 h
  can have its sandbox swept by a concurrent `kyacode status`.
- `kyacode status` may print `WARNING: orphan sweep incomplete` when the
  `~/.kyacode` scan itself fails (e.g. it is not a readable directory); the
  command still succeeds.

> [!WARNING]
> `SIGKILL` (or a second Ctrl-C) kills `kyacode` before its deferred cleanup
> runs, orphaning the sandbox and env wiring: no handler can intercept
> SIGKILL, and the second Ctrl-C resets the signal disposition so it kills
> immediately. On Windows the first Ctrl-C ends the launch exactly like
> POSIX: the interrupt ladder (kyacode's staged Ctrl-C handling) delivers a
> process-group break to the harness tree (including the `.cmd` shim and its
> node/bun descendants), then force-kills the whole tree, which also catches
> grandchildren that daemonized away from the group. Run `kyacode status`
> later; it sweeps orphans.

## Troubleshooting

- Any gateway command (`doctor`, `models`, `launch`) fails with
  ``no token stored (run `kyacode auth`)``: run `kyacode auth` and paste the
  key; `kyacode status` shows whether a key is stored.
- The harness launches but every model call fails with an auth or model
  error: the spawn wiring only points the harness at the gateway. Run
  `kyacode doctor` (a `401`/`403` row means the key was refused, so re-run
  `kyacode auth` with a fresh key) and confirm the id in `kyacode models`.
- A long session on a `[1m]` model never auto-compacts, and `/compact` fails
  with a 400 about the input exceeding the model's context length: expected
  on a 1M id, where Claude Code defers compaction to the gateway. Run
  `/autocompact 800000` once in a session on the model (it persists for that
  model and re-arms threshold compaction with headroom to spare); see
  [1M context with Claude Code](#1m-context-with-claude-code) for the
  alternatives and for recovering a session that is already over the limit.
- The one-line install exits 0 with nothing installed: when the dist
  directory does not yet serve the requested script, curl fails (its own
  error still prints on stderr) and the pipe feeds `sh` an empty script,
  which exits 0 (the site's copy is behind the GitHub release). Retry
  later, or fetch the binary from the
  [releases page](https://github.com/kyaky/kyacode/releases) directly.
- A manual fetch from the GitHub release (the
  [Fallback](#fallback-fetch-from-the-github-release) section) returns 404
  when the release or the asset is missing; check the
  [releases page](https://github.com/kyaky/kyacode/releases).
- A launch or probe fails with
  `gateway redirected to <url> (refused: the hop would carry the key)`: the
  URL answers with a redirect (a CDN or proxy front); point
  `kyacode gateway <url>` at the origin that answers directly.
- `doctor` probes fail: check the `gateway:` line doctor prints first. Fix a
  wrong base URL with `kyacode gateway <url>`; a `401`/`403` row means the
  key was refused, so re-run `kyacode auth` with a fresh key; anything else
  may be a transient gateway outage.
- `doctor` shows 404s on green rows: expected. Four of the five probes
  deliberately send a nonexistent model, and a `404` row reading
  `probe miss confirmed` is the pass evidence for those rows. A confirmed
  probe miss proves the route parses requests and consults its models,
  never that inference, streaming, or tool calls work (doctor prints that
  honesty note on every run).
- Leftover `~/.kyacode/<harness>-<pid>-<random>/` directories: `kyacode
  status` sweeps them; see
  [Storage and security boundaries](#storage-and-security-boundaries).
- `launch` refuses with `<harness> is not installed; install it first`: the
  harnesses without an official installer (see the auto-install note under
  [Commands](#commands)) must be installed by you first; `kyacode status`
  shows which harness binaries were found.
- A hand-edit that breaks `~/.kyacode/config.json` fails every
  gateway-reading command (`doctor`, `status`, `models`, `launch`) with
  `parse <path>: ...`; there is no silent fallback, and `KYA_GATEWAY` does
  not bypass it (the parse error fires before the override).
  `kyacode gateway <url>` repairs the setting without reading the old file.
  If `~/.kyacode` itself is a regular file rather than a directory, the
  error reports it: remove or rename that file, then re-run `kyacode auth`
  and `kyacode gateway <url>`.

## Fallback: fetch from the GitHub release

The install one-liners at the top are all you need. If you prefer to fetch
the binary from the GitHub release yourself (an air-gapped prefetch, a
mirror-averse environment), release assets follow the pattern
`kyacode-<goos>-<goarch>[.exe]`, each with a companion `.sha256` sidecar.

Windows: fetch `kyacode-windows-amd64.exe` from the dist directory
(`https://kyaky.ai/kyacode/`) or download it from the
[releases page](https://github.com/kyaky/kyacode/releases).

A verified fetch for POSIX shells:

```bash
fetch_kyacode() {
  local os arch base t
  os=$(uname -s | tr '[:upper:]' '[:lower:]'); arch=$(uname -m)
  case "$arch" in
    x86_64)        arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) echo "kyacode: unsupported architecture '$arch' (need x86_64 or arm64/aarch64)" >&2; return 1 ;;
  esac
  base="https://github.com/kyaky/kyacode/releases/latest/download"
  t=$(mktemp -d) || return 1
  curl -fL -o "$t/kyacode-$os-$arch"        "$base/kyacode-$os-$arch" \
    || { rm -rf "$t"; echo "kyacode: binary download failed" >&2; return 1; }
  curl -fL -o "$t/kyacode-$os-$arch.sha256" "$base/kyacode-$os-$arch.sha256" \
    || { rm -rf "$t"; echo "kyacode: checksum file download failed" >&2; return 1; }
  (cd "$t" && { sha256sum --check "kyacode-$os-$arch.sha256" 2>/dev/null \
                 || shasum -a 256 --check "kyacode-$os-$arch.sha256"; }) \
    || { rm -rf "$t"; echo "kyacode: checksum mismatch - refusing to install" >&2; return 1; }
  mkdir -p ~/.local/bin || { rm -rf "$t"; return 1; }
  if ! install -m 0755 "$t/kyacode-$os-$arch" ~/.local/bin/kyacode; then
    rm -rf "$t"
    return 1
  fi
  rm -rf "$t"
  return 0
}
fetch_kyacode && echo "installed to ~/.local/bin/kyacode"
```

Every stage gates the install: a download error (404, truncation) or a
checksum mismatch fails loudly and exits non-zero **before `install`
runs**, and the scratch directory is removed either way. The arch case
refuses unmapped `uname -m` values up front instead of requesting a wrong
asset name.

Or with `gh` only:

```bash
os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  x86_64)        arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "kyacode: unsupported architecture '$(uname -m)' (need x86_64 or arm64/aarch64)" >&2; false ;;
esac && gh release download --repo kyaky/kyacode --pattern "kyacode-$os-$arch*"
```

(the unmatched case ends in `false`, so `gh` never runs with an
unset/widened glob; the exit status carries the failure).

`gh` alone stops at the download: it drops `kyacode-$os-$arch` and its
`.sha256` sidecar into the working directory and neither verifies nor
installs them; for the verified install, use the fetch above.

## Build from source

Go ≥ 1.27. There is intentionally no `make` and no build script: the whole
program is a single module with no cgo.

```bash
# local build (darwin/linux/windows, cgo disabled, stripped, trim-pathed)
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/kyacode ./cmd/kyacode
```

Cross-compiling for a release target follows the same recipe with `GOOS` /
`GOARCH` set, e.g.:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/kyacode-linux-arm64 ./cmd/kyacode
```

The full target matrix is in
[`.github/workflows/release.yml`](.github/workflows/release.yml).

A release build additionally stamps the tag as its version: release.yml adds
`-X main.Version=<tag>` to the same `-ldflags`, so a binary built exactly
per the recipe above reports `v0.0.0-dev` under `kyacode version`.

## Repository layout

```text
cmd/kyacode/         CLI entrypoint (dispatch and subcommands; the ladder needs no CLI code)
internal/config/     gateway URL + token path + persistence
internal/rootdir/    the ~/.kyacode name's one owner (pure path resolution; consumers apply their own creation policy)
internal/doctor/     pre-flight probes over the gateway module (entry protocols + compat + catalog)
internal/harness/    runner registry: 11 harnesses (env-only + sandbox); sandbox materialisation and the <harness>-<pid>-<random> grammar (internal/harness/sandbox)
internal/hygiene/    CI/README self-gates: workflow pins, README prose pins, executable install snippets
internal/gateway/    the one keyed transport to the gateway: /v1 join, Bearer shape, typed redirect refusal, /v1/models fetch
internal/ladder/     the interrupt ladder: published handoff, escalation rungs, exit contract
internal/procctl/    process-control primitives (group config, graceful rung, TERM rung, tree force)
scripts/             the installer pair (install.sh, install.ps1)
assets/              README banner artwork (banner.png)
```

Decision records and internal analysis notes are intentionally not tracked
in git; `CONTEXT.md`, the project's vocabulary of record, is tracked at the
repo root.

## Provenance

kyacode is also a demonstration: local AI coding agents on commercial and
open-source harnesses carrying a software project's full lifecycle
(research, development, maintenance, release) through GitHub, with all model
inference on the maintainer's own gateway under local data governance and
sovereignty. 'Local' covers model inference; the harnesses keep their own
upstream update and telemetry channels. The checkable record: the commit
history, the CI and release workflows, and the hygiene tests that pin the
docs to the code.

Development ran on kyacode itself: in the private-era version numbering (the
public releases start at v0.1.0), versions through v4.2 were driven by the
[opencode](https://github.com/sst/opencode) and
[qwen-code](https://github.com/QwenLM/qwen-code) harnesses, every version
after v4.2 by [Claude Code](https://github.com/anthropics/claude-code), on
the same local gateway models (`glm-5.3-flash-nvfp4`, `qwen3.8-flash-next`
and `qwen3.8-27b-nvfp4`), all of it built entirely by AI coding agents,
every change supervised, reviewed and accepted by a human maintainer.

## Acknowledgements

kyacode's design took shape against Restech Technology Services, UNSW's
self-hosted high-performance inference gateway, and this project owes that
gateway a direct debt: its free model access is what made the work possible
at all. kyacode is an independent project and is not affiliated with UNSW;
the acknowledgement is where the lineage ends.

## Issues and security

Bug reports and feature requests go to
[GitHub issues](https://github.com/kyaky/kyacode/issues). For anything
security-sensitive, please reach out privately first (see
[kyaky.ai](https://kyaky.ai)) rather than opening a public issue.

## License

Apache License 2.0. See [LICENSE](LICENSE).

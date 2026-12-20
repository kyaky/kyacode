package main

// The desktop routes build their gateway wiring into a persistent home
// when `codex-desktop on [model]` runs. The gateway URL is baked into
// that home's config.toml, so a later `kyacode gateway` change or a
// KYA_GATEWAY override does not reach it until the home is rebuilt; the
// helpers here read the persisted wiring back and compare it with the
// configured gateway, so `open` refuses stale wiring instead of silently
// routing a session to the previous gateway.

import (
	"fmt"
	"path/filepath"
	"strings"

	"kyacode/internal/config"
	"kyacode/internal/gateway"
	"kyacode/internal/harness"
	"kyacode/internal/shim"
)

// desktopModelForBuild picks the model a desktop gateway home is built
// for: the explicit argument when given; otherwise the model the current
// desktop home already pins when the gateway still serves it, else the
// first chat-capable gateway model (sorted by id, the Resolve order).
// The fallback makes `codex-desktop on` a one-word refresh; a gateway
// listing that cannot be fetched needs an explicit model.
func desktopModelForBuild(ep harness.Endpoint, requested string) (string, error) {
	if requested != "" {
		return requested, nil
	}
	ids, err := ep.Base().Models()
	if err != nil {
		return "", fmt.Errorf("fetch the gateway model list to choose a default model: %w (pass one explicitly: kyacode codex-desktop on <model>)", err)
	}
	served := map[string]bool{}
	var chat []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		served[id] = true
		if harness.GatewayChatModel(id) {
			chat = append(chat, id)
		}
	}
	if len(chat) == 0 {
		return "", fmt.Errorf("the gateway lists no chat models to choose from - pass one explicitly: kyacode codex-desktop on <model> (see `kyacode models`)")
	}
	if home, err := shim.DesktopHomeDir(); err == nil {
		if w, err := harness.ReadCodexHomeWiring(filepath.Join(home, "config.toml")); err == nil && w.Model != "" && served[w.Model] {
			return w.Model, nil
		}
	}
	return chat[0], nil
}

// desktopHomeGateway reads home's persisted wiring and compares its
// base_url with the gateway currently configured.
func desktopHomeGateway(home string) (builtFor, model, want string, stale bool, err error) {
	wiring, rerr := harness.ReadCodexHomeWiring(filepath.Join(home, "config.toml"))
	if rerr != nil {
		return "", "", "", false, fmt.Errorf("read the gateway wiring: %w", rerr)
	}
	builtFor, model = wiring.BaseURL, wiring.Model
	s, lerr := config.Load()
	if lerr != nil {
		return builtFor, model, "", false, fmt.Errorf("resolve the configured gateway: %w", lerr)
	}
	want = gateway.V1Base(s.Gateway)
	stale = builtFor == "" || strings.TrimRight(builtFor, "/") != strings.TrimRight(want, "/")
	return builtFor, model, want, stale, nil
}

// requireDesktopHomeCurrent refuses a home built for another gateway.
// The recovery command is the `codex-desktop on` rebuild, which also
// refreshes the model catalog.
func requireDesktopHomeCurrent(home string) error {
	builtFor, _, want, stale, err := desktopHomeGateway(home)
	if err != nil {
		return fmt.Errorf("cannot check the desktop home at %s: %w", home, err)
	}
	if !stale {
		return nil
	}
	if builtFor == "" {
		return fmt.Errorf("the gateway home at %s has no gateway base_url - run `kyacode codex-desktop on` to rebuild it", home)
	}
	return fmt.Errorf("the gateway home at %s was built for %s, but the configured gateway is %s - run `kyacode codex-desktop on` to rebuild it", home, builtFor, want)
}

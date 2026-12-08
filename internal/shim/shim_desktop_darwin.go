//go:build darwin

package shim

import (
	"fmt"
	"os"
)

// On macOS a kyacode-launched desktop instance is a separate app process
// started with its own environment (`open -n --env ...`), so nothing
// global ever points the user's everyday instance at the shim: the
// environment row decides (desktopEnvMode). No ancestry walk, no
// vanilla passthrough - an everyday instance never spawns the shim.

func resolveDesktopModeDiag() (int, []string) {
	return desktopEnvMode(os.Getenv, ElectronProfileDirValue())
}

// desktopGatewayTarget is the desktop's own home and recorded engine.
func desktopGatewayTarget() (home, engine string, err error) { return macDesktopTarget() }

func desktopVanillaRuntime() (string, bool, error) {
	return "", false, fmt.Errorf("the macOS desktop route has no vanilla passthrough: the everyday instance never spawns the shim")
}

//go:build !windows && !darwin

package shim

import "fmt"

// The desktop personalities exist on Windows (the MSIX/Store app,
// ancestor-chain discrimination) and macOS (environment discrimination,
// shim_desktop_darwin.go). Everywhere else the shim keeps exactly the
// pre-desktop behavior: the enable flag governs, the launch path and
// the extension path are the only consumers.

func resolveDesktopModeDiag() (int, []string) { return desktopModeNone, nil }

func desktopVanillaRuntime() (string, bool, error) {
	return "", false, fmt.Errorf("the Codex desktop backend is Windows-only")
}

// desktopGatewayTarget: the gateway instance runs on the codex-gui home
// with the recorded runtime (the engine `launch codex-gui` harvested the
// catalog with).
func desktopGatewayTarget() (home, engine string, err error) {
	home, err = HomeDir()
	return home, "", err
}

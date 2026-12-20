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

// DesktopManagedRuntime is Windows-only: the desktop app's managed
// runtime (the codex.exe under %LOCALAPPDATA%\OpenAI\Codex\bin) does not
// exist on other platforms.
func DesktopManagedRuntime() (string, error) {
	return "", fmt.Errorf("the Codex desktop app's managed runtime is Windows-only")
}

// DesktopEngine has no recorded engine outside Windows: the desktop
// route does not run there.
func DesktopEngine(home string) (string, error) {
	return "", fmt.Errorf("the Codex desktop app's engine record is Windows-only")
}

// desktopGatewayTarget is unreachable on other platforms
// (resolveDesktopModeDiag always returns none); it keeps the shared Run
// signature and the editor home's shape.
func desktopGatewayTarget() (home, engine string, err error) {
	home, err = HomeDir()
	return home, "", err
}

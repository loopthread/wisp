// Package autostart registers/unregisters Wisp as a login item using
// each platform's standard per-user mechanism (no admin rights):
//   - Linux:   ~/.config/autostart/wisp.desktop
//   - macOS:   ~/Library/LaunchAgents/dev.wisp.app.plist
//   - Windows: HKCU ...\CurrentVersion\Run value "Wisp"
package autostart

import (
	"fmt"
	"os"
)

// Enabled reports whether the login item is currently registered.
func Enabled() bool { return platformEnabled() }

// SetEnabled registers (true) or removes (false) the login item for
// the currently running executable.
func SetEnabled(on bool) error {
	if !on {
		return platformDisable()
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	return platformEnable(exe)
}

package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func autostartFile() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "autostart", "wisp.desktop"), nil
}

func platformEnabled() bool {
	p, err := autostartFile()
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

func platformEnable(exe string) error {
	p, err := autostartFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	quoted := "\"" + strings.NewReplacer(
		"\\", "\\\\",
		"\"", "\\\"",
		"`", "\\`",
		"$", "\\$",
		"%", "%%",
	).Replace(exe) + "\""
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Wisp
Comment=Philips Hue tray control
Exec=%s
Terminal=false
X-GNOME-Autostart-enabled=true
Categories=Utility;
`, quoted)
	return os.WriteFile(p, []byte(content), 0o644)
}

func platformDisable() error {
	p, err := autostartFile()
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

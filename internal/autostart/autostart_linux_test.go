package autostart

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinuxAutostartEscapesDesktopFieldCodes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := platformEnable("/tmp/wisp %20"); err != nil {
		t.Fatal(err)
	}
	p, err := autostartFile()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `Exec="/tmp/wisp %%20"`) {
		t.Fatalf("desktop Exec was not escaped:\n%s", data)
	}
}

func TestLinuxAutostartRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	if Enabled() {
		t.Fatal("should start disabled")
	}
	if err := SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if !Enabled() {
		t.Fatal("should be enabled after SetEnabled(true)")
	}
	p, err := autostartFile()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "[Desktop Entry]") || !strings.Contains(string(data), "Exec=") {
		t.Errorf("unexpected desktop file:\n%s", data)
	}
	if filepath.Base(p) != "wisp.desktop" {
		t.Errorf("unexpected autostart path: %s", p)
	}
	if err := SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if Enabled() {
		t.Fatal("should be disabled after SetEnabled(false)")
	}
}

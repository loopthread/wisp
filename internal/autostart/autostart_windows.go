package autostart

import (
	"fmt"

	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	valueName  = "Wisp"
)

func platformEnabled() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(valueName)
	return err == nil && v != ""
}

func platformEnable(exe string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open Run key: %w", err)
	}
	defer k.Close()
	return k.SetStringValue(valueName, fmt.Sprintf("%q", exe))
}

func platformDisable() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open Run key: %w", err)
	}
	defer k.Close()
	if err := k.DeleteValue(valueName); err != nil {
		// Deleting a missing value is success for our purposes.
		if v, gerr := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.QUERY_VALUE); gerr == nil {
			defer v.Close()
			if _, _, gerr2 := v.GetStringValue(valueName); gerr2 != nil {
				return nil
			}
		}
		return err
	}
	return nil
}

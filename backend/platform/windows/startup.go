//go:build windows

package windows

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

const runKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
const appRegName = "EtherShare"

// SetRunAtStartup enables or disables launching EtherShare on Windows sign-in.
func SetRunAtStartup(enabled bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("open Run registry key: %w", err)
	}
	defer k.Close()

	if !enabled {
		err := k.DeleteValue(appRegName)
		if err == registry.ErrNotExist {
			return nil
		}
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	return k.SetStringValue(appRegName, fmt.Sprintf(`"%s"`, exe))
}

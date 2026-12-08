//go:build windows

package windows

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// GetFreeDiskSpace returns the free bytes available to the current user at dir.
func GetFreeDiskSpace(dir string) (uint64, error) {
	_ = os.MkdirAll(dir, 0o755)
	ptr, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, fmt.Errorf("encode path: %w", err)
	}
	var freeBytesAvailable uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeBytesAvailable, nil, nil); err != nil {
		return 0, fmt.Errorf("GetDiskFreeSpaceEx: %w", err)
	}
	return freeBytesAvailable, nil
}

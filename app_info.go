package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func writeAppInfo(path string, scan *scanMessage, sourceErr error) error {
	if path == "" {
		return nil
	}
	status := "error: no scan data"
	direction := "none"
	if sourceErr != nil {
		status = "error: " + strings.NewReplacer("\r", " ", "\n", " ").Replace(sourceErr.Error())
	} else if scan != nil {
		if scan.Meta.DeviceStatus != [2]uint8{} {
			status = fmt.Sprintf("devicestatus: %02X %02X", scan.Meta.DeviceStatus[0], scan.Meta.DeviceStatus[1])
		} else {
			status = strconv.FormatUint(uint64(scan.Meta.ScanCounter), 10)
			if scan.ObjDir != nil {
				direction = strconv.FormatFloat(*scan.ObjDir, 'f', -1, 64)
			}
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0644)
	if err != nil {
		return fmt.Errorf("open app-info file: %w", err)
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return fmt.Errorf("lock app-info file: %w", err)
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	contents := status + "\n" + direction + "\n"
	if _, err := io.WriteString(file, contents); err != nil {
		return fmt.Errorf("write app-info file: %w", err)
	}
	if err := file.Truncate(int64(len(contents))); err != nil {
		return fmt.Errorf("truncate app-info file: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("flush app-info file: %w", err)
	}
	return nil
}

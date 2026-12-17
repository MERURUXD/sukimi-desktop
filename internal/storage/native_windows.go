package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func invalidName(path string) bool {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return true
	}
	for _, part := range strings.Split(path[len(filepath.VolumeName(path)):], `\`) {
		if part != "" && (!filepath.IsLocal(part) || strings.TrimRight(part, " .") != part || strings.Contains(part, ":")) {
			return true
		}
	}
	return false
}

func linked(info os.FileInfo) bool {
	return info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func singleLink(f *os.File, _ os.FileInfo) error {
	var data windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &data); err != nil {
		return err
	}
	if data.NumberOfLinks != 1 {
		return ErrUnsafe
	}
	return nil
}

func pointer(path string) (*uint16, error) {
	if strings.HasPrefix(path, `\\`) {
		return windows.UTF16PtrFromString(`\\?\UNC\` + path[2:])
	}
	return windows.UTF16PtrFromString(`\\?\` + path)
}

func openLock(path string) (*os.File, error) {
	p, err := pointer(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

func tryLock(f *os.File) error {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrInUse
	}
	return err
}

func available(path string) (uint64, error) {
	p, err := pointer(path)
	if err != nil {
		return 0, err
	}
	var free uint64
	err = windows.GetDiskFreeSpaceEx(p, &free, nil, nil)
	return free, err
}

func diskFull(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}

func publish(from, to string) error {
	a, err := pointer(from)
	if err != nil {
		return err
	}
	b, err := pointer(to)
	if err != nil {
		return err
	}
	return windows.MoveFile(a, b)
}

// An 8.3 alias must contend on the long data directory name used by Shiki.
func lockBase(path string) (string, error) {
	p, err := pointer(path)
	if err != nil {
		return "", err
	}
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
		if errors.Is(err, os.ErrNotExist) {
			return filepath.Base(path), nil
		}
		if err != nil {
			return "", err
		}
		if n < uint32(len(buf)) {
			return filepath.Base(windows.UTF16ToString(buf[:n])), nil
		}
		buf = make([]uint16, n+1)
	}
}

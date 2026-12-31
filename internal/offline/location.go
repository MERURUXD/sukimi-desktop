package offline

import (
	"errors"
	"os"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

// Location distinguishes the lazy app data directory from a directory
// explicitly picked by the user. Never recreate the latter on a different
// volume just because the original drive is no longer mounted.
type Location struct {
	Root     string
	selected bool
	original os.FileInfo
}

var ErrLocationUnavailable = errors.New("offline download directory unavailable")

type missingLocation struct {
	location Location
	cause    error
}

func (e *missingLocation) Error() string {
	return ErrLocationUnavailable.Error() + ": " + e.cause.Error()
}
func (e *missingLocation) Unwrap() error        { return e.cause }
func (e *missingLocation) Is(target error) bool { return target == ErrLocationUnavailable }

// SelectedLocation keeps the identity of the previous directory when
// retrying after a disconnect, without retaining the old account's store.
func SelectedLocation(root string, previous error) Location {
	var missing *missingLocation
	if errors.As(previous, &missing) && missing.location.Root == root {
		return missing.location
	}
	return Location{Root: root, selected: true}
}

func (l Location) probe() (os.FileInfo, error) {
	if !l.selected {
		return nil, nil
	}
	info, err := os.Stat(l.Root)
	if err == nil && (!info.IsDir() || l.original != nil && !os.SameFile(l.original, info)) {
		err = errors.New("the selected folder has changed")
	}
	if err != nil {
		return nil, &missingLocation{l, err}
	}
	return info, nil
}

// Check performs filesystem I/O. Call it on a worker before using the
// in-memory chapter IDs as evidence that files are still accessible.
func (l Location) Check() error {
	_, err := l.probe()
	return err
}

func (s *Store) CheckLocation() error { return s.location.Check() }

func (l Location) Open(owner backend.Account, addr string) (*Store, error) {
	info, err := l.probe()
	if err != nil {
		return nil, err
	}
	l.original = info
	return l.open(owner, addr)
}

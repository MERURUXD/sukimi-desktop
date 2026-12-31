// Package storage manages an embedded Shiki data directory before server startup.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	ErrUnsafe  = errors.New("unsafe Shiki path or file")
	ErrInUse   = errors.New("Shiki directory in use")
	ErrNoSpace = errors.New("insufficient space")
	ErrVerify  = errors.New("Shiki copy verification failed")
	ErrCommit  = errors.New("cannot commit Shiki directory")
)

// IsFull recognizes free-space failures from both file writes and preflight checks.
func IsFull(err error) bool {
	return errors.Is(err, ErrNoSpace) || diskFull(err)
}

func checkPath(path string, source os.FileInfo) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || invalidName(path) {
		return ErrUnsafe
	}
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err == nil {
			if source != nil && p == path && info.Mode().IsRegular() {
				return fs.ErrExist
			}
			if !info.IsDir() || linked(info) || source != nil && os.SameFile(source, info) {
				return ErrUnsafe
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if filepath.Dir(p) == p {
			return nil
		}
	}
}

// Shiki c63c5d45b14a internal/datadir.Acquire keeps a permanent sibling lock
// because restore replaces the data directory while holding its lease.
func acquire(path string) (*os.File, error) {
	base, err := lockBase(path)
	if err != nil {
		return nil, err
	}
	name := filepath.Join(filepath.Dir(path), "."+base+".shiki.lock")
	f, err := openLock(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || linked(info)) {
		err = ErrUnsafe
	}
	if err == nil {
		err = singleLink(f, info)
	}
	if err == nil {
		err = tryLock(f)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Move retains from as a backup. commit must atomically persist to and leave
// the old configuration intact on error. Neither server may start until return.
func Move(ctx context.Context, from, to string, commit func() error) (err error) {
	if commit == nil {
		return fs.ErrInvalid
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	defer func() {
		if diskFull(err) {
			err = errors.Join(ErrNoSpace, err)
		}
	}()
	if err = checkPath(from, nil); err != nil {
		return err
	}
	srcLock, err := acquire(from)
	if err != nil {
		return err
	}
	defer srcLock.Close()
	src, err := os.OpenRoot(from)
	if err != nil {
		return err
	}
	defer src.Close()
	source, err := src.Stat(".")
	if err != nil {
		return err
	}
	if err = checkPath(to, source); err != nil {
		return err
	}
	if err = absent(to); err != nil {
		return err
	}
	parent := filepath.Dir(to)
	// The chosen volume may have been unmounted since scheduling.
	if _, err = os.Stat(parent); err != nil {
		return err
	}
	dstLock, err := acquire(to)
	if err != nil {
		return err
	}
	defer dstLock.Close()
	if err = absent(to); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".shiki-move-")
	if err != nil {
		return err
	}
	dir, err := os.Open(stage)
	if err != nil {
		return err
	}
	owned, statErr := dir.Stat()
	dir.Close()
	if statErr != nil {
		return statErr
	}
	defer func() {
		if err != nil && sameDirectory(stage, owned) {
			err = errors.Join(err, os.RemoveAll(stage))
		}
	}()
	if err = copyTree(ctx, src, stage); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if !sameDirectory(stage, owned) {
		return ErrUnsafe
	}
	if err = publish(stage, to); err != nil {
		return err
	}
	if err = ctx.Err(); err == nil {
		if cause := commit(); cause != nil {
			err = fmt.Errorf("%w: %w", ErrCommit, cause)
		}
	}
	if err != nil {
		if !sameDirectory(to, owned) {
			return errors.Join(err, ErrUnsafe)
		}
		return errors.Join(err, publish(to, stage))
	}
	return nil
}

func sameDirectory(path string, owned os.FileInfo) bool {
	info, err := os.Lstat(path)
	return err == nil && !linked(info) && os.SameFile(info, owned)
}

// RenameNoReplace atomically renames from to the absolute path to, failing
// with an error matching fs.ErrExist instead of replacing an existing target.
// It needs no hard-link support, so it also serves filesystems such as exFAT
// and FAT32.
func RenameNoReplace(from, to string) error {
	return publish(from, to)
}

func absent(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fs.ErrExist
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

var imageName = regexp.MustCompile(`^[0-9a-f]{2}/([0-9a-f]{64}|\.tmp-[0-9]+)$`)

func ClearImages(root string) error {
	if err := checkPath(root, nil); err != nil {
		return err
	}
	lock, err := acquire(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	path := filepath.Join(root, "cache", "images")
	if err = checkPath(path, nil); err != nil {
		return err
	}
	images, err := os.OpenRoot(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer images.Close()
	db, err := os.Lstat(filepath.Join(root, "shiki.db"))
	if err != nil {
		return err
	}
	if !db.Mode().IsRegular() || linked(db) {
		return ErrUnsafe
	}
	var files []string
	err = walk(context.Background(), images, func(name string, info fs.FileInfo) error {
		if !info.IsDir() && imageName.MatchString(name) && (strings.HasPrefix(name[3:], name[:2]) || strings.HasPrefix(name[3:], ".tmp-")) {
			file, err := images.Open(filepath.FromSlash(name))
			if err != nil {
				return err
			}
			defer file.Close()
			if err := singleLink(file, info); err != nil {
				return err
			}
			var header [len("shiki-image-2 ")]byte
			if _, err := io.ReadFull(file, header[:]); err != nil {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					return nil
				}
				return err
			}
			if string(header[:]) != "shiki-image-2 " && string(header[:]) != "shiki-image-1 " {
				return nil
			}
			files = append(files, filepath.FromSlash(name))
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, name := range files {
		if err = images.Remove(name); err != nil {
			return err
		}
	}
	return nil
}

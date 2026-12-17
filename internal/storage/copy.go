package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func walk(ctx context.Context, root *os.Root, visit func(string, fs.FileInfo) error) error {
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if linked(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
			return ErrUnsafe
		}
		return visit(name, info)
	})
}

func checkSpace(ctx context.Context, src *os.Root, free uint64) error {
	return walk(ctx, src, func(_ string, info fs.FileInfo) error {
		if !info.IsDir() {
			if uint64(info.Size()) > free {
				return ErrNoSpace
			}
			free -= uint64(info.Size())
		}
		return nil
	})
}

func copyTree(ctx context.Context, src *os.Root, stage string) error {
	db, err := src.Lstat("shiki.db")
	if err != nil {
		return err
	}
	if !db.Mode().IsRegular() {
		return ErrUnsafe
	}
	free, err := available(stage)
	if err != nil {
		return err
	}
	err = checkSpace(ctx, src, free)
	if err != nil {
		return err
	}
	dst, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer dst.Close()
	buf := make([]byte, 256*1024)
	return walk(ctx, src, func(name string, info fs.FileInfo) error {
		if name == "." {
			return nil
		}
		path := filepath.FromSlash(name)
		if info.IsDir() {
			return dst.Mkdir(path, 0700)
		}
		if err := copyFile(ctx, src, dst, path, info, buf); err != nil {
			return err
		}
		return dst.Chtimes(path, info.ModTime(), info.ModTime())
	})
}

type reader struct {
	ctx  context.Context
	file *os.File
}

func (r reader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(p)
}

func copyFile(ctx context.Context, src, dst *os.Root, path string, info fs.FileInfo, buf []byte) error {
	in, err := src.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	actual, err := in.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(actual, info) {
		return ErrUnsafe
	}
	if err = singleLink(in, actual); err != nil {
		return err
	}
	out, err := dst.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600|info.Mode().Perm()&0100)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.CopyBuffer(io.MultiWriter(out, h), reader{ctx, in}, buf)
	if err == nil {
		err = out.Sync()
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	if n != info.Size() {
		return ErrVerify
	}
	check, err := dst.Open(path)
	if err != nil {
		return err
	}
	defer check.Close()
	sum := h.Sum(nil)
	h.Reset()
	if _, err = io.CopyBuffer(h, reader{ctx, check}, buf); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), sum) {
		return ErrVerify
	}
	return nil
}

//go:build !windows && !darwin

package backend

import "errors"

// Only Windows and macOS are supported; other platforms need to compile.
func protect([]byte) ([]byte, error)   { return nil, errors.ErrUnsupported }
func unprotect([]byte) ([]byte, error) { return nil, errors.ErrUnsupported }

//go:build !windows && !darwin

package backend

import "errors"

// 只做 Windows 与 macOS；其他系统编得过即可。
func protect([]byte) ([]byte, error)   { return nil, errors.ErrUnsupported }
func unprotect([]byte) ([]byte, error) { return nil, errors.ErrUnsupported }

// Package backend defines the interfaces, types, and errors shared by the UI
// and server adapters. It does not depend on a concrete adapter.
package backend

import (
	"context"
	"errors"
	"fmt"
)

// Conn is a connection to one server. Its methods may be called from any
// goroutine. Optional capabilities live in separate interfaces; a successful
// type assertion does not imply that the connected server version supports them.
type Conn interface {
	Kind() Kind
	Books
	Feeds
	Catalog
	Extensions
	Downloads
	Categories
	Meta
	Tracking
	Migration
	Origins
	// Login uses the password only for this request. Invalid credentials yield ErrBadLogin.
	Login(ctx context.Context, username, password string) error
	// Restore resumes an authenticated session using the stored refresh token.
	// Authenticated servers without a usable token return ErrNoToken.
	Restore(ctx context.Context) error
	// SignOut invalidates the local session even if removing the stored token fails.
	// It reports that failure because a later launch could resume the session.
	SignOut() error
	// Fetch reads a file at an opaque server-supplied path, which must start with /.
	Fetch(ctx context.Context, path string) ([]byte, error)
}

// AuthKind identifies the server's authentication method.
type AuthKind int

const (
	AuthNone AuthKind = iota
	AuthLogin
)

type ServerInfo struct {
	Name, Version string
	Auth          AuthKind
	// Instance identifies the backend and dataset for local storage.
	Instance Instance
	// MinVersion is the oldest supported server version. Do not connect when TooOld; direct the user to upgrade.
	MinVersion string
	TooOld     bool
	// VersionUnknown means the version could not be parsed, as with a custom or preview build. Allow the connection and flag it in Settings.
	VersionUnknown bool
}

var (
	ErrUnsupportedAuth = errors.New("unsupported server authentication mode; use no authentication or UI_LOGIN")
	ErrBadLogin        = errors.New("incorrect username or password")
	ErrInvalidFilePath = errors.New("invalid server file path")
	// ErrSetupRequired means the server has no accounts yet; create the first administrator with Accounts.Setup.
	ErrSetupRequired = errors.New("server setup is incomplete")
	ErrTooManyLogins = errors.New("too many failed sign-in attempts; try again later")
	// ErrNotSupported means the connected server does not support the requested feature.
	ErrNotSupported = errors.New("the current server does not support this feature")
	// ErrNoStoreKey means no repository public key was supplied and none could be discovered automatically.
	ErrNoStoreKey = errors.New("could not retrieve the extension repository's public key")
)

// Reasons a server request can be rejected or fail; see ServerError.
var (
	ErrForbidden   = errors.New("permission denied")
	ErrNotFound    = errors.New("not found on the server")
	ErrRejected    = errors.New("server rejected the request")
	ErrUnavailable = errors.New("no plugin is available for this source")
	ErrUpstream    = errors.New("source or plugin repository failed")
	ErrServerBusy  = errors.New("server is busy")
	ErrServer      = errors.New("server error")
)

// ServerError classifies a server failure. Use errors.Is with Kind when
// handling the failure, not a string match on Detail. Detail is the server's
// original message; Err preserves the cause.
type ServerError struct {
	Kind   error
	Detail string
	Err    error
}

func (e *ServerError) Error() string        { return e.Err.Error() }
func (e *ServerError) Is(target error) bool { return target == e.Kind }
func (e *ServerError) Unwrap() error        { return e.Err }

type TokenSaveError struct{ Err error }

func (e *TokenSaveError) Error() string { return "could not save sign-in token: " + e.Err.Error() }
func (e *TokenSaveError) Unwrap() error { return e.Err }

type FileStatusError struct {
	Path, Status string
}

func (e *FileStatusError) Error() string {
	return fmt.Sprintf("could not fetch %s: %s", e.Path, e.Status)
}

// AuthResponseError retains the cause for error inspection. The cause may
// contain credentials or tokens. Display a localized message using StatusCode,
// not the cause.
type AuthResponseError struct {
	StatusCode int
	Err        error
}

func (e *AuthResponseError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("server authentication request failed (HTTP %d)", e.StatusCode)
	}
	return "server authentication request failed"
}

func (e *AuthResponseError) Unwrap() error { return e.Err }

// ErrIncomplete means a successful response lacks required data, such as a
// write acknowledgment. It does not establish that the write did not happen.
var ErrIncomplete = errors.New("server returned an incomplete response")

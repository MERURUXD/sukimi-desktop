package backend

import (
	"context"
	"errors"
	"time"
)

// Accounts covers Shiki account setup, changing your own password, and administrator operations on other accounts.
// This is an optional Conn capability. Use passwords only for the current request; do not persist them or include them in logs or errors.
type Accounts interface {
	// Setup creates and signs in the first administrator on an uninitialized server. token is the content of setup-token in the server's data directory;
	// a mismatch returns ErrForbidden (see ServerError).
	Setup(ctx context.Context, token, name, password string) error
	// ChangePassword changes the current account's password. A wrong current password yields ErrBadLogin. On success, all sessions for that account
	// are invalidated, including this device, whose local token is cleared.
	ChangePassword(ctx context.Context, current, next string) error
	// The remaining methods require an administrator. Resetting a password or deleting an account invalidates its sessions. Administrators cannot delete themselves.
	Users(ctx context.Context) ([]User, error)
	// CreateUser returns ErrNameTaken if the username is already in use.
	CreateUser(ctx context.Context, name, password string, admin bool) (User, error)
	DeleteUser(ctx context.Context, id int) error
	ResetPassword(ctx context.Context, id int, password string) error
}

type User struct {
	ID      int
	Name    string
	Admin   bool
	Created time.Time
}

// MinPasswordLen is Shiki's minimum password length in bytes.
const MinPasswordLen = 8

var ErrNameTaken = errors.New("an account with this username already exists")

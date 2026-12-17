package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
)

// Instance identifies a dataset by backend kind and instance ID. Scope shared
// caches (covers, pages, and upscaled images) to it. A matching address alone
// does not mean the manga and chapter IDs name the same content.
type Instance struct {
	Kind Kind   `json:"kind"`
	ID   string `json:"id"`
}

// SuwayomiAt uses the server address in place of an instance ID. A different
// address is a different instance; trailing slashes are ignored.
func SuwayomiAt(addr string) Instance {
	return Instance{Kind: Suwayomi, ID: strings.TrimRight(addr, "/")}
}

// Key returns the local storage key, or an empty string for an unresolved
// instance. Suwayomi keeps its address as the key for older local data.
func (i Instance) Key() string {
	switch {
	case i.Kind == "" || i.ID == "":
		return ""
	case i.Kind == Suwayomi:
		return i.ID
	}
	return string(i.Kind) + "\n" + i.ID
}

// Account scopes private data such as offline copies, pending progress,
// snapshots, and Bangumi matches. Never open another account's data when the
// current account could not be resolved.
//
// Legacy Suwayomi has no account lookup and uses single-user ID 0. That key
// is the server address. On upgrade, offline.Open lets the first resolved
// real account claim old address-scoped offline copies.
type Account struct {
	Instance
	User  int  `json:"user,omitempty"`
	Known bool `json:"known,omitempty"`
}

// AccountOf constructs an account from a successful lookup.
func AccountOf(server Instance, user int) Account {
	return Account{Instance: server, User: user, Known: true}
}

// Resolved requires Known even for user 0: a zero user ID is not proof that
// the lookup succeeded.
func (a Account) Resolved() bool {
	return a.Known && a.User >= 0 && a.Instance.Key() != ""
}

// Key returns the private storage key, or an empty string if not resolved.
func (a Account) Key() string {
	switch {
	case !a.Resolved():
		return ""
	case a.Kind == Suwayomi && a.User == 0:
		return a.Instance.Key()
	}
	return a.Instance.Key() + "\n" + strconv.Itoa(a.User)
}

// Unclaimed represents old Suwayomi data stored by address without an
// account. It shares the key used by legacy single-user ID 0.
func (i Instance) Unclaimed() Account {
	return AccountOf(i, 0)
}

// DirName hashes a storage key into a directory name. Reject an empty key
// before calling it; hashing an empty string still yields a name.
func DirName(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

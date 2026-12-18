package suwayomi

import (
	"errors"
	"strings"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

// settingsAccountWire is the current-account payload shared by download, library/source, sync, and backup settings.
// Administrators and accounts with MANAGE_SETTINGS can change global settings. Generated download code refers to it by its older name.
type settingsAccountWire struct {
	ID          *int      `json:"id"`
	Roles       *[]string `json:"roles"`
	Permissions *[]string `json:"permissions"`
}

type downloadSettingsAccountWire = settingsAccountWire

var errSettingsAccountResponse = errors.New("incomplete permissions response for the current account")

func (w settingsAccountWire) access() (userID int, global bool, err error) {
	if w.ID == nil || w.Roles == nil || w.Permissions == nil || *w.ID < 0 {
		return 0, false, errSettingsAccountResponse
	}
	for _, role := range *w.Roles {
		if role == "ADMIN" {
			global = true
		}
	}
	for _, permission := range *w.Permissions {
		if permission == "MANAGE_SETTINGS" {
			global = true
		}
	}
	return *w.ID, global, nil
}

func (w settingsAccountWire) value() (backend.DownloadSettingsAccess, error) {
	id, global, err := w.access()
	if err != nil {
		return backend.DownloadSettingsAccess{}, errDownloadSettingsResponse
	}
	return backend.DownloadSettingsAccess{UserID: id, CanManageGlobal: global}, nil
}

// isLegacyAccountError recognizes query validation failures for missing user, roles, or permissions on older servers.
// In that case, use the legacy single-user behavior with global settings access.
func isLegacyAccountError(err error) bool {
	var list gqlerror.List
	if !errors.As(err, &list) || len(list) == 0 {
		return false
	}
	for _, item := range list {
		if item == nil || !isLegacyAccountMessage(item.Message) {
			return false
		}
	}
	return true
}

func isLegacyAccountMessage(message string) bool {
	message = strings.ToLower(message)
	validation := strings.Contains(message, "validation") ||
		strings.Contains(message, "cannot query field") ||
		strings.Contains(message, "fieldundefined") ||
		strings.Contains(message, "unknown field")
	if !validation {
		return false
	}
	unknown := strings.Contains(message, "undefined") ||
		strings.Contains(message, "unknown") ||
		strings.Contains(message, "cannot query field") ||
		strings.Contains(message, "does not exist") ||
		strings.Contains(message, "not defined") ||
		strings.Contains(message, "not found")
	if !unknown {
		return false
	}
	for _, field := range []string{"user", "roles", "permissions"} {
		if messageNamesMissingField(message, field) {
			return true
		}
	}
	return false
}

func messageNamesMissingField(message, field string) bool {
	patterns := []string{
		"cannot query field '" + field + "'",
		`cannot query field "` + field + `"`,
		"cannot query field `" + field + "`",
		"field '" + field + "'",
		`field "` + field + `"`,
		"field `" + field + "`",
		"fieldundefined@[" + field + "]",
		"fieldundefined@[" + field + " ",
	}
	for _, pattern := range patterns {
		if strings.Contains(message, pattern) {
			return true
		}
	}
	return false
}

package suwayomi

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/backend"
)

type foreignValidatedBackup struct{}

func (foreignValidatedBackup) Name() string                                    { return "forged.tachibk" }
func (foreignValidatedBackup) Size() int64                                     { return 11 }
func (foreignValidatedBackup) MissingSources() []backend.MissingBackupSource   { return nil }
func (foreignValidatedBackup) MissingTrackers() []backend.MissingBackupTracker { return nil }
func (foreignValidatedBackup) MetaAccounts() []int                             { return nil }

type foreignConfirmation struct{}

func (foreignConfirmation) Options() backend.RestoreOptions {
	return backend.RestoreOptions{IncludeServerSettings: true}
}

type foreignJob struct{}

func (foreignJob) ID() string { return "restore-1" }

func restoreSessionHandler(op string, _ map[string]any, _ *backupFakeUpload) (any, []string, int) {
	switch op {
	case "BackupSettingsAccount":
		return commonBackupAccess()
	case "ValidateBackup":
		return map[string]any{"validateBackup": map[string]any{"missingSources": []any{}, "missingTrackers": []any{}}}, nil, 0
	case "RestoreBackup":
		return map[string]any{"restoreBackup": map[string]any{"id": "restore-1"}}, nil, 0
	case "RestoreStatus":
		return map[string]any{"restoreStatus": map[string]any{"state": "SUCCESS", "mangaProgress": 3, "totalManga": 3}}, nil, 0
	default:
		return nil, []string{"unknown operation"}, 0
	}
}

// Restore tokens belong to the Session that issued them. Reject foreign validation results, confirmations, and tasks before sending a request.
func TestSessionRestoreRejectsForeignTokens(t *testing.T) {
	_, fake, _, session := newBackupTestClient(t, restoreSessionHandler, nil)
	ctx := context.Background()
	file := func() *bytes.Reader { return bytes.NewReader([]byte("backup-data")) }

	if _, err := session.RestoreBackup(ctx, foreignValidatedBackup{}, file(), foreignConfirmation{}); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("Unexpected result for fabricated validation result and confirmation: %v", err)
	}
	if _, err := session.RestoreBackup(ctx, nil, file(), nil); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("Unexpected result for empty validation result and confirmation: %v", err)
	}
	if n := len(fake.uploadsCopy()); n != 0 {
		t.Fatalf("Fabricated token also triggered %d uploads", n)
	}
	validated, err := session.ValidateBackup(ctx, file(), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.RestoreBackup(ctx, validated, file(), foreignConfirmation{}); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("Unexpected result for valid validation result with fabricated confirmation: %v", err)
	}
	if _, err := session.RestoreStatus(ctx, foreignJob{}); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("Unexpected result for a forged restore job: %v", err)
	}
	if n := len(fake.uploadsCopy()); n != 1 {
		t.Fatalf("Only validation should upload, exactly once; got %d uploads", n)
	}
	if n := fake.operationCount("RestoreBackup") + fake.operationCount("RestoreStatus"); n != 0 {
		t.Fatalf("Fabricated token also triggered %d restore requests", n)
	}
}

func TestSessionRestoreRoundTrip(t *testing.T) {
	_, _, _, session := newBackupTestClient(t, restoreSessionHandler, nil)
	ctx := context.Background()
	var server backend.Backups = session
	validated, err := server.ValidateBackup(ctx, bytes.NewReader([]byte("backup-data")), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	confirmation := server.ConfirmRestore(validated, backend.RestoreOptions{})
	job, err := server.RestoreBackup(ctx, validated, bytes.NewReader([]byte("backup-data")), confirmation)
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := server.RestoreBackup(ctx, validated, bytes.NewReader([]byte("backup-data")), confirmation); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("The same confirmation was accepted twice: %v", err)
	}
	status, err := server.RestoreStatus(ctx, job)
	if err != nil || status.State != backend.RestoreSuccess || !status.Succeeded() {
		t.Fatalf("Unexpected restore progress: %+v, %v", status, err)
	}
}

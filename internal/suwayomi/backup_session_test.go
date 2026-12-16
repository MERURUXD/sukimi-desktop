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

// 恢复令牌只认 Session 自己发出的：别处造的校验结果、确认与任务一律在发请求前拒绝。
func TestSessionRestoreRejectsForeignTokens(t *testing.T) {
	_, fake, _, session := newBackupTestClient(t, restoreSessionHandler, nil)
	ctx := context.Background()
	file := func() *bytes.Reader { return bytes.NewReader([]byte("backup-data")) }

	if _, err := session.RestoreBackup(ctx, foreignValidatedBackup{}, file(), foreignConfirmation{}); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("伪造的校验结果与确认：%v", err)
	}
	if _, err := session.RestoreBackup(ctx, nil, file(), nil); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("空的校验结果与确认：%v", err)
	}
	if n := len(fake.uploadsCopy()); n != 0 {
		t.Fatalf("伪造令牌也上传了 %d 次", n)
	}
	validated, err := session.ValidateBackup(ctx, file(), "demo.tachibk")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.RestoreBackup(ctx, validated, file(), foreignConfirmation{}); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("真校验结果配伪造的确认：%v", err)
	}
	if _, err := session.RestoreStatus(ctx, foreignJob{}); !errors.Is(err, backend.ErrBackupSessionChanged) {
		t.Fatalf("伪造的恢复任务：%v", err)
	}
	if n := len(fake.uploadsCopy()); n != 1 {
		t.Fatalf("只有校验应上传一次，实际 %d 次", n)
	}
	if n := fake.operationCount("RestoreBackup") + fake.operationCount("RestoreStatus"); n != 0 {
		t.Fatalf("伪造令牌也发出了 %d 次恢复请求", n)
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
		t.Fatalf("恢复：%v", err)
	}
	if _, err := server.RestoreBackup(ctx, validated, bytes.NewReader([]byte("backup-data")), confirmation); !errors.Is(err, backend.ErrBackupConfirmation) {
		t.Fatalf("同一确认用了两次：%v", err)
	}
	status, err := server.RestoreStatus(ctx, job)
	if err != nil || status.State != backend.RestoreSuccess || !status.Succeeded() {
		t.Fatalf("恢复进度 %+v, %v", status, err)
	}
}

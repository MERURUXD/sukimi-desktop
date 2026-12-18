package apitest

import (
	"fmt"
	"net/http"
)

// backupPath is the URL returned by CreateBackup. Like the real endpoint, it is under /api/v1 and requires a token.
const backupPath = "/api/v1/backup/export/file/suwayomi.tachibk"

// SetBackup configures the file created by CreateBackup. It defaults to an empty file.
func (f *Server) SetBackup(data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.backup = data
}

func createBackupResponse() string {
	return fmt.Sprintf(`{"createBackup":{"url":%q}}`, backupPath)
}

func (f *Server) serveBackupFile(w http.ResponseWriter) {
	f.mu.Lock()
	data := f.backup
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Write(data)
}

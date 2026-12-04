package apitest

import (
	"fmt"
	"net/http"
)

// backupPath 是 CreateBackup 回的下载地址，与真服务端一样在 /api/v1 下、要带令牌。
const backupPath = "/api/v1/backup/export/file/suwayomi.tachibk"

// SetBackup 设好 CreateBackup 生成的备份文件内容；没设时生成的是空文件。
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

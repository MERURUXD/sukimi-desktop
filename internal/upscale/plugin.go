package upscale

import (
	"archive/zip"
	"compress/flate"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	ErrNoDirectory      = errors.New("upscale: plugin root directory is unavailable")
	ErrUnknownEngine    = errors.New("upscale: unknown engine")
	ErrInstallBusy      = errors.New("upscale: engine install or uninstall is already in progress")
	ErrChecksumMismatch = errors.New("upscale: downloaded archive checksum mismatch")
	ErrUnsafeArchive    = errors.New("upscale: archive contains unsafe path or exceeded limits")
)

const (
	manifestName = "manifest.json"
	staleAge     = time.Hour
)

type installManifest struct {
	Engine  EngineID `json:"engine"`
	Version string   `json:"version"`
	SHA256  string   `json:"sha256"`
}

// EngineInstall 描述本机已验证可用的引擎安装信息。
type EngineInstall struct {
	Spec      EngineSpec
	Dir       string
	ExePath   string
	SizeBytes int64
}

// Manager 负责可选 AI 超分引擎的下载、校验、原子安装、卸载与残留清理。
type Manager struct {
	root       string
	httpClient *http.Client
	catalog    map[EngineID]EngineSpec
	order      []EngineID

	mu   sync.Mutex
	busy map[EngineID]bool
}

// NewManager 创建插件管理器；root 为空时仅可只读查询（返回未安装）。
func NewManager(root string) *Manager {
	return NewManagerWith(root, nil, nil)
}

// NewManagerWith 创建带自定义 HTTP 客户端与引擎目录的插件管理器（主要供测试使用）。
func NewManagerWith(root string, client *http.Client, engines []EngineSpec) *Manager {
	if client == nil {
		client = &http.Client{}
	}
	if len(engines) == 0 {
		engines = platformEngines()
	}
	cat := make(map[EngineID]EngineSpec, len(engines))
	order := make([]EngineID, 0, len(engines))
	for _, e := range engines {
		cat[e.ID] = e
		order = append(order, e.ID)
	}
	return &Manager{
		root:       root,
		httpClient: client,
		catalog:    cat,
		order:      order,
		busy:       make(map[EngineID]bool),
	}
}

// Engines 返回当前管理器目录中的所有引擎定义（保持固定顺序）。
func (m *Manager) Engines() []EngineSpec {
	out := make([]EngineSpec, 0, len(m.order))
	for _, id := range m.order {
		if e, ok := m.catalog[id]; ok {
			out = append(out, e)
		}
	}
	return out
}

// Lookup 查询当前管理器目录中的单个引擎定义。
func (m *Manager) Lookup(id EngineID) (EngineSpec, bool) {
	return m.spec(id)
}

func (m *Manager) engineDir(id EngineID) string {
	return filepath.Join(m.root, string(id))
}

func (m *Manager) spec(id EngineID) (EngineSpec, bool) {
	e, ok := m.catalog[id]
	return e, ok
}

// Installed 检查指定引擎是否完整可用，并返回路径与占用字节。
func (m *Manager) Installed(id EngineID) (EngineInstall, bool) {
	if m.root == "" {
		return EngineInstall{}, false
	}
	spec, ok := m.spec(id)
	if !ok {
		return EngineInstall{}, false
	}
	dir := m.engineDir(id)
	raw, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return EngineInstall{}, false
	}
	var mf installManifest
	if json.Unmarshal(raw, &mf) != nil || mf.Engine != spec.ID || mf.Version != spec.Version ||
		!strings.EqualFold(mf.SHA256, spec.SHA256) {
		return EngineInstall{}, false
	}
	var exePath string
	if spec.Executable != "" {
		exePath = filepath.Join(dir, filepath.FromSlash(spec.Executable))
		if !validPluginFile(exePath) {
			return EngineInstall{}, false
		}
	}
	for _, reqFile := range spec.RequiredFiles {
		if !validPluginFile(filepath.Join(dir, filepath.FromSlash(reqFile))) {
			return EngineInstall{}, false
		}
	}
	for _, reqDir := range spec.RequiredDirs {
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(reqDir))); err != nil || !info.IsDir() {
			return EngineInstall{}, false
		}
	}
	size := dirSize(dir)
	if id == EngineCoreMLWaifu {
		size += dirSize(waifuCacheDir(m.root))
	}
	return EngineInstall{
		Spec:      spec,
		Dir:       dir,
		ExePath:   exePath,
		SizeBytes: size,
	}, true
}

// InstalledMap 返回全部支持引擎的就绪映射，供内容路由器直接读取。
func (m *Manager) InstalledMap() map[EngineID]bool {
	out := make(map[EngineID]bool, len(m.catalog))
	for id := range m.catalog {
		_, ok := m.Installed(id)
		out[id] = ok
	}
	return out
}

func (m *Manager) acquire(id EngineID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy[id] {
		return false
	}
	m.busy[id] = true
	return true
}

func (m *Manager) release(id EngineID) {
	m.mu.Lock()
	delete(m.busy, id)
	m.mu.Unlock()
}

// Install 下载、校验并原子安装指定的超分引擎。
func (m *Manager) Install(ctx context.Context, id EngineID, onProgress func(done, total int64)) error {
	if m.root == "" {
		return ErrNoDirectory
	}
	spec, ok := m.spec(id)
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownEngine, id)
	}
	if !m.acquire(id) {
		return ErrInstallBusy
	}
	defer m.release(id)

	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return err
	}

	zipFile, err := os.CreateTemp(m.root, ".dl-"+string(id)+"-*.zip")
	if err != nil {
		return err
	}
	zipPath := zipFile.Name()
	defer os.Remove(zipPath)

	if err := m.downloadArchive(ctx, spec, zipFile, onProgress); err != nil {
		zipFile.Close()
		return err
	}
	if err := zipFile.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	stageDir, err := os.MkdirTemp(m.root, ".stage-"+string(id)+"-*")
	if err != nil {
		return err
	}
	removeStage := true
	defer func() {
		if removeStage {
			os.RemoveAll(stageDir)
		}
	}()

	if spec.SingleFile != "" {
		rel, ok := safeZipRel(spec.SingleFile, "")
		if !ok || rel == "" {
			return fmt.Errorf("%w: invalid target path %q", ErrUnsafeArchive, spec.SingleFile)
		}
		dstPath := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			return err
		}
		if spec.zipModel != nil {
			if err := inflateModel(zipPath, dstPath); err != nil {
				return err
			}
		} else if err := os.Rename(zipPath, dstPath); err != nil {
			f, openErr := os.Open(zipPath)
			if openErr != nil {
				return openErr
			}
			_, copyErr := copyLimitedFile(dstPath, f, MaxExtractedBytes)
			f.Close()
			if copyErr != nil {
				return copyErr
			}
		}
	} else {
		if err := extractSafeZip(zipPath, stageDir); err != nil {
			return err
		}
	}
	if spec.ID == EngineCoreMLWaifu && spec.zipModel != nil {
		// A killed worker can leave a partially compiled cache without a manifest.
		if _, ok := m.Installed(spec.ID); !ok {
			cache := waifuCacheDir(m.root)
			if err := os.RemoveAll(cache); err != nil {
				return err
			}
			defer func() {
				if removeStage {
					os.RemoveAll(cache)
				}
			}()
		}
		if err := prepareWaifu(ctx, stageDir, filepath.Join(stageDir, waifuFile)); err != nil {
			return err
		}
	}
	if err := validateAndStamp(stageDir, spec); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := swapDir(stageDir, m.engineDir(id), m.root, string(id)); err != nil {
		return err
	}
	removeStage = false
	return nil
}

// Uninstall 安全移除已安装的引擎目录。
func (m *Manager) Uninstall(id EngineID) error {
	if m.root == "" {
		return ErrNoDirectory
	}
	if _, ok := m.spec(id); !ok {
		return fmt.Errorf("%w: %s", ErrUnknownEngine, id)
	}
	if !m.acquire(id) {
		return ErrInstallBusy
	}
	defer m.release(id)

	if id == EngineCoreMLWaifu {
		if err := os.RemoveAll(waifuCacheDir(m.root)); err != nil {
			return err
		}
	}
	target := m.engineDir(id)
	if _, err := os.Stat(target); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	trash, err := os.MkdirTemp(m.root, ".trash-"+string(id)+"-*")
	if err != nil {
		return os.RemoveAll(target)
	}
	os.Remove(trash)
	if err := os.Rename(target, trash); err != nil {
		return os.RemoveAll(target)
	}
	return os.RemoveAll(trash)
}

// SweepStale 清理超过一小时的下载、暂存和卸载残留目录。
func (m *Manager) SweepStale() {
	if m.root == "" {
		return
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-staleAge)
	for _, e := range entries {
		name := e.Name()
		if name == filepath.Base(waifuCacheDir(m.root)) {
			if _, known := m.spec(EngineCoreMLWaifu); !known {
				continue
			}
			if _, installed := m.Installed(EngineCoreMLWaifu); installed {
				continue
			}
		} else if !strings.HasPrefix(name, ".dl-") && !strings.HasPrefix(name, ".stage-") &&
			!strings.HasPrefix(name, ".old-") && !strings.HasPrefix(name, ".trash-") {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		os.RemoveAll(filepath.Join(m.root, name))
	}
}

func (m *Manager) downloadArchive(ctx context.Context, spec EngineSpec, dst *os.File, onProgress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spec.URL, nil)
	if err != nil {
		return err
	}
	if part := spec.zipModel; part != nil {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", part.offset, part.offset+spec.ArchiveBytes-1))
		req.Header.Set("Accept-Encoding", "identity")
	}
	res, err := m.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	var skip int64
	body := io.Reader(res.Body)
	limit, total := int64(MaxArchiveBytes), res.ContentLength
	if part := spec.zipModel; part != nil {
		limit, total = spec.ArchiveBytes, spec.ArchiveBytes
		switch res.StatusCode {
		case http.StatusPartialContent:
			want := fmt.Sprintf("bytes %d-%d/%d", part.offset, part.offset+limit-1, part.assetSize)
			if res.Header.Get("Content-Range") != want {
				return fmt.Errorf("%w: unexpected model content range", ErrUnsafeArchive)
			}
		case http.StatusOK:
			// A proxy may ignore Range. Read only through the selected member.
			skip = part.offset
			total += skip
			limit = total
			body = io.LimitReader(body, limit)
		default:
			return fmt.Errorf("upscale: download failed with HTTP %d", res.StatusCode)
		}
	} else {
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("upscale: download failed with HTTP %d", res.StatusCode)
		}
		if total > limit {
			return fmt.Errorf("%w: archive exceeds %d bytes", ErrUnsafeArchive, limit)
		}
		if total <= 0 {
			total = spec.ArchiveBytes
		}
	}

	hasher := sha256.New()
	limited := io.LimitReader(body, limit+1)
	buf := make([]byte, 64<<10)
	var done int64
	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > limit {
				return fmt.Errorf("%w: archive exceeds %d bytes", ErrUnsafeArchive, limit)
			}
			start := min(skip, int64(n))
			skip -= start
			if _, err := dst.Write(buf[start:n]); err != nil {
				return err
			}
			hasher.Write(buf[start:n])
			if onProgress != nil {
				onProgress(done, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err := dst.Sync(); err != nil {
		return err
	}
	gotSum := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(gotSum, spec.SHA256) {
		return fmt.Errorf("%w: got %s, want %s", ErrChecksumMismatch, gotSum, spec.SHA256)
	}
	return nil
}

func inflateModel(src, dst string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	r := flate.NewReader(f)
	defer r.Close()
	_, err = copyLimitedFile(dst, r, MaxExtractedBytes)
	return err
}

func extractSafeZip(zipPath, dstDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	if len(zr.File) > MaxExtractedFiles {
		return fmt.Errorf("%w: %d files exceeds limit %d", ErrUnsafeArchive, len(zr.File), MaxExtractedFiles)
	}

	stripPrefix, err := commonTopPrefix(zr.File)
	if err != nil {
		return err
	}

	var totalBytes int64
	cleanDst := filepath.Clean(dstDir)
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink %q", ErrUnsafeArchive, f.Name)
		}
		rel, ok := safeZipRel(f.Name, stripPrefix)
		if !ok {
			return fmt.Errorf("%w: invalid entry %q", ErrUnsafeArchive, f.Name)
		}
		if rel == "" {
			continue
		}
		outPath := filepath.Join(cleanDst, filepath.FromSlash(rel))
		if outPath != cleanDst && !strings.HasPrefix(outPath, cleanDst+string(filepath.Separator)) {
			return fmt.Errorf("%w: escapes target %q", ErrUnsafeArchive, f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(outPath, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		n, copyErr := copyLimitedFile(outPath, rc, MaxExtractedBytes-totalBytes)
		rc.Close()
		if copyErr != nil {
			return copyErr
		}
		totalBytes += n
	}
	return nil
}

func commonTopPrefix(files []*zip.File) (string, error) {
	prefix := ""
	for _, f := range files {
		rel, ok := safeZipRel(f.Name, "")
		if !ok {
			return "", fmt.Errorf("%w: invalid entry %q", ErrUnsafeArchive, f.Name)
		}
		if rel == "" {
			continue
		}
		head, _, hasSlash := strings.Cut(rel, "/")
		if !hasSlash && !f.FileInfo().IsDir() {
			return "", nil // 根目录存在直接文件，不剥离
		}
		if prefix == "" {
			prefix = head
		} else if prefix != head {
			return "", nil
		}
	}
	if prefix == "" {
		return "", nil
	}
	return prefix + "/", nil
}

func safeZipRel(raw, stripPrefix string) (string, bool) {
	s := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(s, "/") || strings.Contains(s, ":") {
		return "", false
	}
	trimmed := strings.TrimSuffix(s, "/")
	if trimmed == "" {
		return "", true
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	if stripPrefix != "" {
		top := strings.TrimSuffix(stripPrefix, "/")
		if cleaned == top {
			return "", true
		}
		cleaned = strings.TrimPrefix(cleaned, stripPrefix)
	}
	return cleaned, true
}

func copyLimitedFile(outPath string, rc io.Reader, remaining int64) (int64, error) {
	if remaining <= 0 {
		return 0, fmt.Errorf("%w: extracted bytes exceed %d", ErrUnsafeArchive, MaxExtractedBytes)
	}
	out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	n, err := io.Copy(out, io.LimitReader(rc, remaining+1))
	if err != nil {
		return 0, err
	}
	if n > remaining {
		return 0, fmt.Errorf("%w: extracted bytes exceed %d", ErrUnsafeArchive, MaxExtractedBytes)
	}
	return n, nil
}

func validPluginFile(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func validateAndStamp(stageDir string, spec EngineSpec) error {
	if spec.Executable != "" {
		exePath := filepath.Join(stageDir, filepath.FromSlash(spec.Executable))
		if !validPluginFile(exePath) {
			return fmt.Errorf("upscale: missing executable %s", spec.Executable)
		}
	}
	for _, reqFile := range spec.RequiredFiles {
		if !validPluginFile(filepath.Join(stageDir, filepath.FromSlash(reqFile))) {
			return fmt.Errorf("upscale: missing required file %s", reqFile)
		}
	}
	for _, reqDir := range spec.RequiredDirs {
		if info, err := os.Stat(filepath.Join(stageDir, filepath.FromSlash(reqDir))); err != nil || !info.IsDir() {
			return fmt.Errorf("upscale: missing required model directory %s", reqDir)
		}
	}
	mf, err := json.MarshalIndent(installManifest{
		Engine:  spec.ID,
		Version: spec.Version,
		SHA256:  strings.ToLower(spec.SHA256),
	}, "", "  ")
	if err != nil {
		return err
	}
	mf = append(mf, '\n')
	return os.WriteFile(filepath.Join(stageDir, manifestName), mf, 0o644)
}

// swapDir 用临时改名在 Windows 上实现原子替换目录；失败时尽可能恢复旧目录。
func swapDir(stageDir, targetDir, root, id string) error {
	var backupDir string
	if _, err := os.Stat(targetDir); err == nil {
		tmp, err := os.MkdirTemp(root, ".old-"+id+"-*")
		if err != nil {
			return err
		}
		os.Remove(tmp)
		if err := os.Rename(targetDir, tmp); err != nil {
			return err
		}
		backupDir = tmp
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, targetDir)
		}
		return err
	}
	if backupDir != "" {
		os.RemoveAll(backupDir)
	}
	return nil
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

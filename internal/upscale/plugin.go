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

	"github.com/MERURUXD/sukimi-desktop/internal/storage"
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

// EngineInstall describes a verified local engine installation.
type EngineInstall struct {
	Spec      EngineSpec
	Dir       string
	ExePath   string
	SizeBytes int64
}

// Manager downloads, verifies, atomically installs, uninstalls, and cleans up optional upscaling engines.
type Manager struct {
	root       string
	httpClient *http.Client
	catalog    map[EngineID]EngineSpec
	order      []EngineID

	mu   sync.Mutex
	busy map[EngineID]bool
}

// An empty root makes NewManager read-only and engines report as not installed.
func NewManager(root string) *Manager {
	return NewManagerWith(root, nil, nil)
}

// NewManagerWith takes a custom HTTP client and engine directory, primarily for tests.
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

// Engines lists the manager's engine definitions in fixed order.
func (m *Manager) Engines() []EngineSpec {
	out := make([]EngineSpec, 0, len(m.order))
	for _, id := range m.order {
		if e, ok := m.catalog[id]; ok {
			out = append(out, e)
		}
	}
	return out
}

// Lookup returns one engine definition from the manager.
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

func readManifest(dir string, id EngineID) (installManifest, bool) {
	var mf installManifest
	raw, err := os.ReadFile(filepath.Join(dir, manifestName))
	ok := err == nil && json.Unmarshal(raw, &mf) == nil && mf.Engine == id
	return mf, ok
}

// Use a v2 installation in place only with its original manifest and initial component set. Later upgrades use a separate directory.
func (m *Manager) legacyDir(spec EngineSpec) (string, bool) {
	if _, known := legacyComponents[spec.ID]; !known {
		return "", false
	}
	dir := m.engineDir("directml")
	mf, ok := readManifest(dir, "directml")
	return dir, ok && mf.Version == "20261205-ort1.24.4" && strings.EqualFold(mf.SHA256, "4308e8c16fc9cefb1c92746777b5d516d0265e5043048c58f67599109c7da90a")
}

var legacyComponents = map[EngineID]installManifest{
	EngineDirectML: {Version: "1.24.4-1.15.4", SHA256: "05211322e375570b9f28142e71053857c1f5ac16383205ed8855a5ead1c96d9c"},
	EngineSpan:     {Version: "3.0.0-op17", SHA256: "913db8b411fdf637e476fea85ed2c0f68ddf52ffd0c3f232dcf69ca339424e4c"},
	EngineWaifu:    {Version: "3.0.0-fp16", SHA256: "f2f07c8ef458be294119b5e22ad8ffcc261f95b64607d539385381e064108556"},
}

// Present includes a previous version that can be updated or removed.
func (m *Manager) Present(id EngineID) bool {
	spec, ok := m.spec(id)
	if !ok || m.root == "" {
		return false
	}
	if _, ok := readManifest(m.engineDir(id), id); ok {
		return true
	}
	dir, ok := m.legacyDir(spec)
	return ok && len(spec.RequiredFiles) > 0 && validPluginFile(filepath.Join(dir, spec.RequiredFiles[0]))
}

// Installed verifies an engine and reports its path and on-disk size.
func (m *Manager) Installed(id EngineID) (EngineInstall, bool) {
	if m.root == "" {
		return EngineInstall{}, false
	}
	spec, ok := m.spec(id)
	if !ok {
		return EngineInstall{}, false
	}
	dir := m.engineDir(id)
	mf, ok := readManifest(dir, id)
	legacy := false
	if !ok {
		dir, legacy = m.legacyDir(spec)
		original := legacyComponents[id]
		if !legacy || spec.Version != original.Version || spec.SHA256 != original.SHA256 {
			return EngineInstall{}, false
		}
	} else if mf.Version != spec.Version || !strings.EqualFold(mf.SHA256, spec.SHA256) {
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
	var size int64
	if legacy {
		for _, name := range spec.RequiredFiles {
			if info, err := os.Stat(filepath.Join(dir, name)); err == nil {
				size += info.Size()
			}
		}
	} else {
		size = dirSize(dir)
	}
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

// InstalledMap exposes ready engines to the content router.
func (m *Manager) InstalledMap() map[EngineID]bool {
	out := make(map[EngineID]bool, len(m.catalog))
	for id := range m.catalog {
		_, ok := m.Installed(id)
		out[id] = ok
	}
	return out
}

// Models sharing DLLs must never replace or remove them during another install.
func (m *Manager) acquire(id EngineID) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	dep := m.catalog[id].RequiresEngine
	if m.busy[id] || m.busy[dep] {
		return false
	}
	m.busy[id] = true
	if dep != "" {
		m.busy[dep] = true
	}
	return true
}

func (m *Manager) release(id EngineID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.busy, id)
	delete(m.busy, m.catalog[id].RequiresEngine)
}

// Install downloads, verifies, and publishes the selected engine atomically.
func (m *Manager) Install(ctx context.Context, id EngineID, onProgress func(done, total int64)) (err error) {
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

	parts := []EngineSpec{spec}
	if spec.RequiresEngine != "" {
		dep, ok := m.spec(spec.RequiresEngine)
		if !ok {
			return ErrUnknownEngine
		}
		if _, ready := m.Installed(dep.ID); !ready {
			parts = []EngineSpec{dep}
			if _, ready := m.Installed(id); !ready {
				parts = append(parts, spec)
			}
		}
	}
	var total, completed int64
	for _, part := range parts {
		total += part.ArchiveBytes
	}
	stages := make([]string, len(parts))
	defer func() {
		for _, dir := range stages {
			if dir != "" {
				os.RemoveAll(dir)
			}
		}
	}()
	// Keep previous directories until the runtime, model, and compile cache for the same installation batch have all committed.
	var finishes []func(bool) error
	defer func() {
		keep := err == nil
		for i := len(finishes) - 1; i >= 0; i-- {
			if finishErr := finishes[i](keep); finishErr != nil {
				err = errors.Join(err, finishErr)
			}
		}
	}()
	for index, part := range parts {
		dir, err := os.MkdirTemp(m.root, ".stage-"+string(part.ID)+"-*")
		if err != nil {
			return err
		}

		stages[index] = dir

		total -= part.ArchiveBytes
		var received int64
		err = m.prepare(ctx, part, dir, func(done, size int64) {
			received = done
			if onProgress != nil {
				onProgress(completed+done, completed+size+total)
			}
		})
		if err != nil {
			return err
		}
		if part.ID == EngineCoreMLWaifu && part.zipModel != nil {
			// Core ML must compile at its final path. Preserve the old cache during upgrades and restore it along with the model on failure.
			if _, ready := m.Installed(part.ID); !ready {
				empty, makeErr := os.MkdirTemp(m.root, ".stage-coreml-cache-*")
				if makeErr != nil {
					return makeErr
				}

				finish, swapErr := swapDir(empty, waifuCacheDir(m.root), m.root, "coreml-cache")
				if swapErr != nil {
					os.RemoveAll(empty)
					return swapErr
				}
				stages = append(stages, empty)
				finishes = append(finishes, finish)
			}
			if err := prepareWaifu(ctx, dir, filepath.Join(dir, waifuFile)); err != nil {
				return err
			}
		}
		completed += received
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for i, part := range parts {
		finish, err := swapDir(stages[i], m.engineDir(part.ID), m.root, string(part.ID))
		if err != nil {
			return err
		}
		finishes = append(finishes, finish)
	}
	return nil
}

func (m *Manager) prepare(ctx context.Context, spec EngineSpec, stageDir string, onProgress func(int64, int64)) error {
	id := spec.ID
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
	if err := ctx.Err(); err != nil {
		return err
	}
	return validateAndStamp(stageDir, spec)
}

// Uninstall removes the installed engine directory.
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

	for _, other := range m.catalog {
		if other.RequiresEngine == id && m.Present(other.ID) {
			return ErrInstallBusy
		}
	}
	spec := m.catalog[id]
	if err := m.removeComponent(spec); err != nil {
		return err
	}
	if spec.RequiresEngine != "" {
		for _, other := range m.catalog {
			if other.RequiresEngine == spec.RequiresEngine && m.Present(other.ID) {
				return nil
			}
		}
		if dep, ok := m.spec(spec.RequiresEngine); ok {
			return m.removeComponent(dep)
		}
	}
	return nil
}

func (m *Manager) removeComponent(spec EngineSpec) error {
	id := spec.ID
	if dir, ok := m.legacyDir(spec); ok {
		if id == EngineDirectML {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		} else {
			if err := os.Remove(filepath.Join(dir, spec.RequiredFiles[0])); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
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
		return err
	}
	os.Remove(trash)
	if err := os.Rename(target, trash); err != nil {
		return err
	}
	return os.RemoveAll(trash)
}

// SweepStale removes download, staging, and uninstall leftovers older than one hour.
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
			if m.Present(EngineCoreMLWaifu) {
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
	if err := storage.SyncFile(dst); err != nil {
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
			return "", nil // Do not strip a wrapper directory when files already exist at the root.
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

// swapDir replaces a Windows directory via temporary renames and restores the previous directory on failure when possible.
func swapDir(stageDir, targetDir, root, id string) (func(bool) error, error) {
	var backupDir string
	if _, err := os.Stat(targetDir); err == nil {
		tmp, err := os.MkdirTemp(root, ".old-"+id+"-*")
		if err != nil {
			return nil, err
		}
		os.Remove(tmp)
		if err := os.Rename(targetDir, tmp); err != nil {
			return nil, err
		}
		backupDir = tmp
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		if backupDir != "" {
			_ = os.Rename(backupDir, targetDir)
		}
		return nil, err
	}
	return func(keep bool) error {
		if !keep {
			if err := os.Rename(targetDir, stageDir); err != nil {
				return err
			}
			if backupDir != "" {
				return os.Rename(backupDir, targetDir)
			}
		} else if backupDir != "" {
			os.RemoveAll(backupDir)
		}
		return nil
	}, nil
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

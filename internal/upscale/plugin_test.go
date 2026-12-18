package upscale

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func buildTestZip(t *testing.T, entries map[string]string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

func TestManagerInstallStripPrefixUpgradeAndUninstall(t *testing.T) {
	zipBytes, sum := buildTestZip(t, map[string]string{
		"directml-pack/onnxruntime.dll":                     "ort-v1",
		"directml-pack/DirectML.dll":                        "dml-v1",
		"directml-pack/onnxruntime_providers_shared.dll":    "shared-v1",
		"directml-pack/models/noise1_scale2x.onnx":          "w2x-v1",
		"directml-pack/models/ijanai_v3detail_span_2x.onnx": "span-v1",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "plugins")
	mgr := NewManager(root)
	mgr.catalog[EngineDirectML] = EngineSpec{
		ID:           EngineDirectML,
		Name:         "sukimi-upscale-directml",
		Version:      "v1",
		URL:          srv.URL,
		SHA256:       sum,
		ArchiveBytes: int64(len(zipBytes)),
		RequiredFiles: []string{
			"onnxruntime.dll",
			"DirectML.dll",
			"onnxruntime_providers_shared.dll",
			"models/noise1_scale2x.onnx",
			"models/ijanai_v3detail_span_2x.onnx",
		},
		RequiredDirs: []string{"models"},
	}

	var lastDone, lastTotal int64
	err := mgr.Install(context.Background(), EngineDirectML, func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if lastDone != int64(len(zipBytes)) || lastTotal != int64(len(zipBytes)) {
		t.Fatalf("Progress callback is inaccurate: done=%d total=%d want=%d", lastDone, lastTotal, len(zipBytes))
	}

	inst, ok := mgr.Installed(EngineDirectML)
	if !ok || inst.SizeBytes == 0 {
		t.Fatalf("Plugin was not ready after installation: ok=%v inst=%+v", ok, inst)
	}
	if got, err := os.ReadFile(filepath.Join(inst.Dir, "onnxruntime.dll")); err != nil || string(got) != "ort-v1" {
		t.Fatalf("Top-level directory was not stripped correctly or file contents were wrong: got=%q err=%v", got, err)
	}

	// Cover upgrading to v2.
	zipV2, sumV2 := buildTestZip(t, map[string]string{
		"onnxruntime.dll":                     "ort-v2",
		"DirectML.dll":                        "dml-v2",
		"onnxruntime_providers_shared.dll":    "shared-v2",
		"models/noise1_scale2x.onnx":          "w2x-v2",
		"models/ijanai_v3detail_span_2x.onnx": "span-v2",
	})
	zipBytes = zipV2
	specV2 := mgr.catalog[EngineDirectML]
	specV2.Version = "v2"
	specV2.SHA256 = sumV2
	specV2.ArchiveBytes = int64(len(zipV2))
	mgr.catalog[EngineDirectML] = specV2

	if err := mgr.Install(context.Background(), EngineDirectML, nil); err != nil {
		t.Fatalf("In-place upgrade failed: %v", err)
	}
	inst2, ok := mgr.Installed(EngineDirectML)
	if !ok {
		t.Fatal("Plugin was not ready after the upgrade")
	}
	if got, _ := os.ReadFile(filepath.Join(inst2.Dir, "onnxruntime.dll")); string(got) != "ort-v2" {
		t.Fatalf("Old contents remained after upgrading: %q", got)
	}

	if err := mgr.Uninstall(EngineDirectML); err != nil {
		t.Fatalf("Uninstall failed: %v", err)
	}
	if _, ok := mgr.Installed(EngineDirectML); ok {
		t.Fatal("Plugin is still reported as installed after uninstalling")
	}
}

func TestManagerInstallSingleFileAddon(t *testing.T) {
	rawONNX := []byte("fake-animesharp-v4-onnx-payload")
	sum := sha256.Sum256(rawONNX)
	sumHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(rawONNX)
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "plugins")
	mgr := NewManagerWith(root, srv.Client(), []EngineSpec{
		{
			ID:            EngineAnimeSharpV4,
			Name:          "animesharp-v4",
			Version:       "v1",
			URL:           srv.URL,
			SHA256:        sumHex,
			ArchiveBytes:  int64(len(rawONNX)),
			SingleFile:    "models/animesharp_v4_fast_rcan_pu_2x.onnx",
			RequiredFiles: []string{"models/animesharp_v4_fast_rcan_pu_2x.onnx"},
			RequiredDirs:  []string{"models"},
		},
	})

	if err := mgr.Install(context.Background(), EngineAnimeSharpV4, nil); err != nil {
		t.Fatalf("Single-file model installation failed: %v", err)
	}
	inst, ok := mgr.Installed(EngineAnimeSharpV4)
	if !ok || inst.SizeBytes == 0 {
		t.Fatalf("Single-file model was not ready after installation: ok=%v inst=%+v", ok, inst)
	}
	got, err := os.ReadFile(filepath.Join(inst.Dir, "models", "animesharp_v4_fast_rcan_pu_2x.onnx"))
	if err != nil || !bytes.Equal(got, rawONNX) {
		t.Fatalf("Incorrect single-file model contents: err=%v got=%q", err, got)
	}
	if err := mgr.Uninstall(EngineAnimeSharpV4); err != nil {
		t.Fatalf("Uninstalling the single-file model failed: %v", err)
	}
	if _, ok := mgr.Installed(EngineAnimeSharpV4); ok {
		t.Fatal("Plugin is still reported as installed after uninstalling")
	}
}

func TestManagerRejectsBadChecksumAndZipSlip(t *testing.T) {
	badBytes, _ := buildTestZip(t, map[string]string{
		"onnxruntime.dll":                     "ort",
		"DirectML.dll":                        "dml",
		"onnxruntime_providers_shared.dll":    "shared",
		"models/noise1_scale2x.onnx":          "w2x",
		"models/ijanai_v3detail_span_2x.onnx": "span",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(badBytes)
	}))
	defer srv.Close()

	root := t.TempDir()
	mgr := NewManager(root)
	mgr.catalog[EngineDirectML] = EngineSpec{
		ID:           EngineDirectML,
		Version:      "v1",
		URL:          srv.URL,
		SHA256:       "0000000000000000000000000000000000000000000000000000000000000000",
		RequiredDirs: []string{"models"},
	}

	if err := mgr.Install(context.Background(), EngineDirectML, nil); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Expected ErrChecksumMismatch, got %v", err)
	}

	slipBytes, slipSum := buildTestZip(t, map[string]string{
		"../evil.txt":                "boom",
		"models/noise1_scale2x.onnx": "p",
	})
	badBytes = slipBytes
	spec := mgr.catalog[EngineDirectML]
	spec.SHA256 = slipSum
	mgr.catalog[EngineDirectML] = spec

	if err := mgr.Install(context.Background(), EngineDirectML, nil); !errors.Is(err, ErrUnsafeArchive) {
		t.Fatalf("Expected ErrUnsafeArchive for a path traversal entry, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "evil.txt")); err == nil {
		t.Fatal("A path traversal entry was written to disk")
	}
}

func TestManagerSweepStale(t *testing.T) {
	root := t.TempDir()
	mgr := NewManager(root)
	oldDir := filepath.Join(root, ".stage-directml-old")
	freshDir := filepath.Join(root, ".stage-directml-fresh")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(freshDir, 0o755); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(oldDir, past, past)

	mgr.SweepStale()
	if _, err := os.Stat(oldDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Stale leftover directory was not cleaned up")
	}
	if _, err := os.Stat(freshDir); err != nil {
		t.Fatal("A newly created staging directory should not be removed")
	}
}

func TestManagerRequiredFilesForDLLPlugin(t *testing.T) {
	goodZip, goodSum := buildTestZip(t, map[string]string{
		"onnxruntime.dll":                     "ort",
		"DirectML.dll":                        "dml",
		"onnxruntime_providers_shared.dll":    "shared",
		"models/noise1_scale2x.onnx":          "onnx",
		"models/ijanai_v3detail_span_2x.onnx": "span",
	})
	badZip, badSum := buildTestZip(t, map[string]string{
		"onnxruntime.dll":            "ort",
		"models/noise1_scale2x.onnx": "onnx",
	})

	payload := badZip
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	root := t.TempDir()
	mgr := NewManagerWith(root, srv.Client(), []EngineSpec{
		{
			ID:           EngineDirectML,
			Name:         "sukimi-upscale-directml",
			Version:      "v1",
			URL:          srv.URL,
			SHA256:       badSum,
			ArchiveBytes: int64(len(badZip)),
			RequiredFiles: []string{
				"onnxruntime.dll",
				"DirectML.dll",
				"onnxruntime_providers_shared.dll",
				"models/noise1_scale2x.onnx",
				"models/ijanai_v3detail_span_2x.onnx",
			},
			RequiredDirs: []string{"models"},
		},
	})

	if err := mgr.Install(context.Background(), EngineDirectML, nil); err == nil {
		t.Fatal("Install should fail when DirectML.dll is missing")
	}

	payload = goodZip
	spec := mgr.catalog[EngineDirectML]
	spec.SHA256 = goodSum
	spec.ArchiveBytes = int64(len(goodZip))
	mgr.catalog[EngineDirectML] = spec

	if err := mgr.Install(context.Background(), EngineDirectML, nil); err != nil {
		t.Fatalf("Installing the complete DLL plugin failed: %v", err)
	}
	inst, ok := mgr.Installed(EngineDirectML)
	if !ok || inst.ExePath != "" || inst.SizeBytes == 0 {
		t.Fatalf("DLL plugin readiness status is incorrect: ok=%v inst=%+v", ok, inst)
	}
	// Removing a model file must immediately make Installed report it unavailable.
	if err := os.Remove(filepath.Join(inst.Dir, "models", "ijanai_v3detail_span_2x.onnx")); err != nil {
		t.Fatal(err)
	}
	if _, ok := mgr.Installed(EngineDirectML); ok {
		t.Fatal("Plugin should not be reported as installed after a required model file is removed")
	}
}

func TestIndependentWindowsModels(t *testing.T) {
	root := t.TempDir()
	runtimeZip, hash := buildTestZip(t, map[string]string{"ort.dll": "runtime"})
	model := []byte("weights")
	sum := sha256.Sum256(model)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/runtime" {
			requests.Add(1)
			w.Write(runtimeZip)
			return
		}
		w.Write(model)
	}))
	defer srv.Close()
	specs := []EngineSpec{{ID: EngineDirectML, URL: srv.URL + "/runtime", SHA256: hash, ArchiveBytes: int64(len(runtimeZip)), RequiredFiles: []string{"ort.dll"}}}
	for _, id := range []EngineID{EngineAnimeSharpV4, EngineSpan, EngineWaifu} {
		specs = append(specs, EngineSpec{ID: id, RequiresEngine: EngineDirectML, Version: "1", URL: srv.URL, SHA256: hex.EncodeToString(sum[:]), ArchiveBytes: int64(len(model)), SingleFile: "weights", RequiredFiles: []string{"weights"}})
	}
	restart := func() *Manager { return NewManagerWith(root, srv.Client(), specs) }
	m := restart()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	total := int64(len(runtimeZip) + len(model))
	if err := m.Install(ctx, EngineAnimeSharpV4, func(done, size int64) {
		if size != total {
			t.Errorf("download size = %d, want %d", size, total)
		}
		if done == total {
			cancel()
		}
	}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if m.Present(EngineDirectML) || m.Present(EngineAnimeSharpV4) {
		t.Fatal("cancel committed a partial installation")
	}
	specs[1].SHA256 = "bad"
	if err := restart().Install(t.Context(), EngineAnimeSharpV4, nil); !errors.Is(err, ErrChecksumMismatch) || m.Present(EngineDirectML) {
		t.Fatalf("failed verification left runtime: %v", err)
	}
	specs[1].SHA256 = hex.EncodeToString(sum[:])
	requests.Store(0)
	for _, spec := range specs[1:] {
		if err := restart().Install(t.Context(), spec.ID, nil); err != nil {
			t.Fatal(err)
		}
		if !restart().InstalledMap()[spec.ID] {
			t.Fatal(spec.ID)
		}
	}
	specs[1].Version = "2"
	next := restart()
	if _, ok := next.Installed(EngineAnimeSharpV4); ok || !next.Present(EngineAnimeSharpV4) {
		t.Fatal("missing update")
	}
	if err := next.Install(t.Context(), EngineAnimeSharpV4, nil); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatalf("runtime downloaded %d times", requests.Load())
	}
	if err := next.Uninstall(EngineDirectML); !errors.Is(err, ErrInstallBusy) {
		t.Fatal(err)
	}
	for i, spec := range specs[1:] {
		if err := next.Uninstall(spec.ID); err != nil {
			t.Fatal(err)
		}
		if restart().Present(spec.ID) || restart().Present(EngineDirectML) != (i < 2) {
			t.Fatalf("wrong dependency lifetime after removing %s", spec.ID)
		}
	}
}

func TestLegacyDirectMLInPlace(t *testing.T) {
	root := t.TempDir()
	old := EngineSpec{ID: "directml", Version: "20261205-ort1.24.4", SHA256: "4308e8c16fc9cefb1c92746777b5d516d0265e5043048c58f67599109c7da90a"}
	dir := filepath.Join(root, string(old.ID))
	if err := os.MkdirAll(filepath.Join(dir, "models"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, spec := range defaultEngines[:3] {
		for _, name := range spec.RequiredFiles {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := validateAndStamp(dir, old); err != nil {
		t.Fatal(err)
	}
	restart := func() *Manager { return NewManagerWith(root, nil, defaultEngines) }
	m := restart()
	if !ModelAvailable(ModelIJaNaiV3SPAN, m.InstalledMap()) || !ModelAvailable(ModelWaifu2xV3Art, m.InstalledMap()) {
		t.Fatal("legacy models unavailable")
	}
	if err := m.Uninstall(EngineWaifu); err != nil {
		t.Fatal(err)
	}
	ready := restart().InstalledMap()
	if ready[EngineWaifu] || !ModelAvailable(ModelIJaNaiV3SPAN, ready) {
		t.Fatal(ready)
	}
	if err := restart().Uninstall(EngineSpan); err != nil {
		t.Fatal(err)
	}
	if restart().Present(EngineDirectML) {
		t.Fatal("legacy runtime left behind")
	}
}

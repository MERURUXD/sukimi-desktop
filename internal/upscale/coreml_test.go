package upscale

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCoreMLPluginInstallsOnlyVerifiedModel(t *testing.T) {
	const (
		prefix = "unused archive prefix"
		suffix = "unused archive suffix"
		model  = "synthetic model"
	)
	var packed bytes.Buffer
	f, err := flate.NewWriter(&packed, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(model)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	payload := packed.Bytes()
	full := append(append([]byte(prefix), payload...), suffix...)
	end := len(prefix) + len(payload) - 1
	wantRange := fmt.Sprintf("bytes=%d-%d", len(prefix), end)
	wantContentRange := fmt.Sprintf("bytes %d-%d/%d", len(prefix), end, len(full))

	for _, name := range []string{"partial", "full", "wrong-range", "wrong-hash", "cancel-final"} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if got := req.Header.Get("Range"); got != wantRange {
					t.Errorf("Range = %q, want %q", got, wantRange)
				}
				if name == "full" {
					_, _ = w.Write(full)
					return
				}
				value := wantContentRange
				if name == "wrong-range" {
					value = "bytes 0-4/5"
				}
				w.Header().Set("Content-Range", value)
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(payload)
			}))
			defer server.Close()
			spec := coreMLEngine
			spec.URL = server.URL
			spec.ArchiveBytes = int64(len(payload))
			spec.SHA256 = fmt.Sprintf("%x", sha256.Sum256(payload))
			spec.zipModel = &zipModelRange{offset: int64(len(prefix)), assetSize: int64(len(full))}
			if name == "wrong-hash" {
				spec.SHA256 = fmt.Sprintf("%x", sha256.Sum256(nil))
			}
			mgr := NewManagerWith(t.TempDir(), server.Client(), []EngineSpec{spec})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := mgr.Install(ctx, spec.ID, func(done, total int64) {
				if name == "full" && total != int64(len(prefix)+len(payload)) {
					t.Errorf("full response progress excludes prefix: %d", total)
				}
				if name == "cancel-final" && done == total {
					cancel()
				}
			})
			if name == "cancel-final" {
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancel at full download: got %v, want context.Canceled", err)
				}
				if _, ok := mgr.Installed(spec.ID); ok {
					t.Fatal("canceled download left an installation")
				}
				return
			}
			if name == "wrong-range" || name == "wrong-hash" {
				if err == nil {
					t.Fatal("unverified download was installed")
				}
				if _, ok := mgr.Installed(spec.ID); ok {
					t.Fatal("failed download left a usable installation")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			inst, ok := mgr.Installed(spec.ID)
			if !ok {
				t.Fatal("verified model was not installed")
			}
			data, err := os.ReadFile(filepath.Join(inst.Dir, spanFile))
			if err != nil || string(data) != model {
				t.Fatalf("model = %q, error = %v", data, err)
			}
			if err := mgr.Uninstall(spec.ID); err != nil {
				t.Fatal(err)
			}
			if _, ok := mgr.Installed(spec.ID); ok {
				t.Fatal("model is still installed")
			}
		})
	}
}

func TestCoreMLInstalledRejectsStaleDigestAndEmptyModel(t *testing.T) {
	root := t.TempDir()
	spec := coreMLEngine
	mgr := NewManagerWith(root, nil, []EngineSpec{spec})
	dir := filepath.Join(root, string(spec.ID))
	path := filepath.Join(dir, spanFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("synthetic model"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := validateAndStamp(dir, spec); err != nil {
		t.Fatal(err)
	}
	if _, ok := mgr.Installed(spec.ID); !ok {
		t.Fatal("verified model was not recognized")
	}
	updated := spec
	updated.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte("different source")))
	if _, ok := NewManagerWith(root, nil, []EngineSpec{updated}).Installed(spec.ID); ok {
		t.Error("an old model was accepted after changing the digest without changing the version")
	}
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, ok := mgr.Installed(spec.ID); ok {
		t.Error("an empty model was accepted as installed")
	}
}

func TestCoreMLUsesSPANAndIsolatesOutputCache(t *testing.T) {
	installed := map[EngineID]bool{EngineCoreML: true}
	decision := Route(RouteRequest{
		Mode:      ModeAI,
		Profile:   ImageProfile{Width: 512, Height: 768},
		Model:     ModelWaifu2xV3Art,
		Installed: installed,
	})
	if decision.Kind != DecisionAI || decision.Model != ModelIJaNaiV3SPAN {
		t.Fatalf("Core ML route = %+v", decision)
	}
	if ModelAvailable(ModelWaifu2xV3Art, installed) || ModelAvailable(ModelAnimeSharpV4, installed) {
		t.Fatal("unavailable model is exposed on Core ML")
	}
	hash := sha256.Sum256([]byte("synthetic input"))
	legacy := CacheKey(1, 2, ModelIJaNaiV3SPAN, hash)
	if CacheKeyForModel(1, 2, ModelIJaNaiV3SPAN, hash, installed) == legacy {
		t.Fatal("Core ML shares the DirectML cache key")
	}
	windows := map[EngineID]bool{EngineDirectML: true}
	if CacheKeyForModel(1, 2, ModelIJaNaiV3SPAN, hash, windows) != legacy {
		t.Fatal("existing DirectML cache key changed")
	}
}

func TestCoreMLWaifuIndependentInstallAndCache(t *testing.T) {
	only := map[EngineID]bool{EngineCoreMLWaifu: true}
	both := map[EngineID]bool{EngineCoreMLWaifu: true, EngineCoreML: true}
	if !HasInstalled(only) || ModelAvailable(ModelIJaNaiV3SPAN, only) || ModelAvailable(ModelAnimeSharpV4, both) {
		t.Fatal("incorrect model availability")
	}
	for _, installed := range []map[EngineID]bool{only, both} {
		got := Route(RouteRequest{Mode: ModeAuto, Profile: ImageProfile{Width: 820, Height: 1200}, Installed: installed})
		if got.Kind != DecisionAI || got.Model != ModelWaifu2xV3Art {
			t.Fatalf("default route = %+v", got)
		}
	}
	hash := sha256.Sum256([]byte("synthetic page"))
	key := CacheKeyForModel(1, 2, ModelWaifu2xV3Art, hash, only)
	if key == CacheKey(1, 2, ModelWaifu2xV3Art, hash) || key != CacheKeyForModel(1, 2, ModelWaifu2xV3Art, hash, both) {
		t.Fatal("Waifu2x cache depends on DirectML or SPAN")
	}
}

func TestCoreMLWaifuWorkerUsesCroppedTiles(t *testing.T) {
	root := t.TempDir()
	spec := coreMLWaifuEngine
	mgr := NewManagerWith(root, nil, []EngineSpec{spec})
	dir := mgr.engineDir(spec.ID)
	model := filepath.Join(dir, spec.SingleFile)
	if err := os.MkdirAll(filepath.Dir(model), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(model, []byte("fake"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := validateAndStamp(dir, spec); err != nil {
		t.Fatal(err)
	}
	sess := &fakeTileSession{onTile: func(ctx context.Context, inSide, outSide int, in, out []float32) error {
		if inSide != 256 || outSide != 480 {
			return fmt.Errorf("wrong tile: %d -> %d", inSide, outSide)
		}
		return identityTile2x(ctx, inSide, outSide, in, out)
	}}
	runner := NewONNXRunner(mgr, GPUAuto)
	defer runner.Close()
	runner.spawn = func() (workerTransport, error) {
		return newPipeWorkerTransport(func(plugin, path string, id int) (tileSession, error) {
			if plugin != dir || path != model || id != GPUAuto {
				return nil, errors.New("wrong Core ML session")
			}
			return sess, nil
		}), nil
	}
	out, err := runner.RunBatch(context.Background(), ModelWaifu2xV3Art, []BatchInput{{ID: "a", Data: samplePNGBytes(t, 251, 79)}})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out["a"]))
	if err != nil || img.Bounds() != image.Rect(0, 0, 502, 158) {
		t.Fatalf("wrong output: %v", err)
	}
	for _, x := range []int{0, 471, 472, 479, 480, 501} {
		r, g, b, _ := img.At(x, 50).RGBA()
		if r>>8 != 120 || g>>8 != 160 || b>>8 != 200 {
			t.Fatalf("unexpected seam at %d", x)
		}
	}
	runner.StopEngine(spec.ID)
	if sess.closed.Load() != 1 {
		t.Fatal("Waifu2x session still open")
	}
	cache := waifuCacheDir(root)
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * staleAge)
	if err := os.Chtimes(cache, past, past); err != nil {
		t.Fatal(err)
	}
	mgr.SweepStale()
	if _, err := os.Stat(cache); err != nil {
		t.Fatal("sweep removed installed cache")
	}
	if err := mgr.Uninstall(spec.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("compiled model cache still present")
	}
}

func TestSweepAbandonedWaifuCompilation(t *testing.T) {
	root := t.TempDir()
	mgr := NewManagerWith(root, nil, []EngineSpec{coreMLWaifuEngine})
	cache := waifuCacheDir(root)
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	mgr.SweepStale()
	if _, err := os.Stat(cache); err != nil {
		t.Fatal("sweep removed active compilation")
	}
	past := time.Now().Add(-2 * staleAge)
	if err := os.Chtimes(cache, past, past); err != nil {
		t.Fatal(err)
	}
	mgr.SweepStale()
	if _, err := os.Stat(cache); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("abandoned cache still present")
	}
}

func TestWaifuUpgradeRestoresCacheOnConversionFailure(t *testing.T) {
	root := t.TempDir()
	cache := waifuCacheDir(root)
	if err := os.Mkdir(cache, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(cache, "compiled")
	if err := os.WriteFile(marker, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	spec := coreMLWaifuEngine
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("invalid graph"))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	spec.ArchiveBytes = int64(buf.Len())
	spec.zipModel = &zipModelRange{assetSize: spec.ArchiveBytes}
	spec.SHA256 = fmt.Sprintf("%x", sha256.Sum256(buf.Bytes()))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(buf.Bytes()) }))
	defer srv.Close()
	spec.URL = srv.URL
	m := NewManagerWith(root, srv.Client(), []EngineSpec{spec})
	if err := m.Install(t.Context(), spec.ID, nil); err == nil {
		t.Fatal("accepted invalid graph")
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "previous" {
		t.Fatalf("lost previous cache: %v", err)
	}
}

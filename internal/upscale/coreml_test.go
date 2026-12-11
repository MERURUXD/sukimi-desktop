package upscale

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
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

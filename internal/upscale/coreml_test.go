package upscale

import (
	"bytes"
	"compress/flate"
	"context"
	"crypto/sha256"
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

	for _, name := range []string{"partial", "full", "wrong-range", "wrong-hash"} {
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
			err := mgr.Install(context.Background(), spec.ID, nil)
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

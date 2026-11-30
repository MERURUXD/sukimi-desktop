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
		"waifu2x-pack/waifu2x-ncnn-vulkan.exe":      "fake-exe-v1",
		"waifu2x-pack/models-cunet/scale2.0x.param": "param",
		"waifu2x-pack/models-cunet/scale2.0x.bin":   "bin",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(zipBytes)
	}))
	defer srv.Close()

	root := filepath.Join(t.TempDir(), "plugins")
	mgr := NewManager(root)
	mgr.catalog[EngineWaifu2x] = EngineSpec{
		ID:           EngineWaifu2x,
		Name:         "waifu2x-ncnn-vulkan",
		Version:      "v1",
		URL:          srv.URL,
		SHA256:       sum,
		ArchiveBytes: int64(len(zipBytes)),
		Executable:   "waifu2x-ncnn-vulkan.exe",
		RequiredDirs: []string{"models-cunet"},
	}

	var lastDone, lastTotal int64
	err := mgr.Install(context.Background(), EngineWaifu2x, func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("Install 失败：%v", err)
	}
	if lastDone != int64(len(zipBytes)) || lastTotal != int64(len(zipBytes)) {
		t.Fatalf("进度回调不准确：done=%d total=%d want=%d", lastDone, lastTotal, len(zipBytes))
	}

	inst, ok := mgr.Installed(EngineWaifu2x)
	if !ok || inst.SizeBytes == 0 {
		t.Fatalf("安装后未识别为就绪：ok=%v inst=%+v", ok, inst)
	}
	if got, err := os.ReadFile(inst.ExePath); err != nil || string(got) != "fake-exe-v1" {
		t.Fatalf("顶层目录剥离或文件内容异常：got=%q err=%v", got, err)
	}

	// 覆盖升级到 v2
	zipV2, sumV2 := buildTestZip(t, map[string]string{
		"waifu2x-ncnn-vulkan.exe":      "fake-exe-v2",
		"models-cunet/scale2.0x.param": "param2",
	})
	zipBytes = zipV2
	specV2 := mgr.catalog[EngineWaifu2x]
	specV2.Version = "v2"
	specV2.SHA256 = sumV2
	specV2.ArchiveBytes = int64(len(zipV2))
	mgr.catalog[EngineWaifu2x] = specV2

	if err := mgr.Install(context.Background(), EngineWaifu2x, nil); err != nil {
		t.Fatalf("覆盖升级失败：%v", err)
	}
	inst2, ok := mgr.Installed(EngineWaifu2x)
	if !ok {
		t.Fatal("升级后未识别为就绪")
	}
	if got, _ := os.ReadFile(inst2.ExePath); string(got) != "fake-exe-v2" {
		t.Fatalf("升级后仍是旧内容：%q", got)
	}

	if err := mgr.Uninstall(EngineWaifu2x); err != nil {
		t.Fatalf("Uninstall 失败：%v", err)
	}
	if _, ok := mgr.Installed(EngineWaifu2x); ok {
		t.Fatal("卸载后仍报告已安装")
	}
}

func TestManagerRejectsBadChecksumAndZipSlip(t *testing.T) {
	badBytes, _ := buildTestZip(t, map[string]string{
		"waifu2x-ncnn-vulkan.exe":      "exe",
		"models-cunet/scale2.0x.param": "p",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(badBytes)
	}))
	defer srv.Close()

	root := t.TempDir()
	mgr := NewManager(root)
	mgr.catalog[EngineWaifu2x] = EngineSpec{
		ID:           EngineWaifu2x,
		Version:      "v1",
		URL:          srv.URL,
		SHA256:       "0000000000000000000000000000000000000000000000000000000000000000",
		Executable:   "waifu2x-ncnn-vulkan.exe",
		RequiredDirs: []string{"models-cunet"},
	}

	if err := mgr.Install(context.Background(), EngineWaifu2x, nil); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("期望校验失败 ErrChecksumMismatch，实际：%v", err)
	}

	// 构造含 ../ 越界路径的 zip，并给出匹配 SHA256，检验 zip-slip 防护
	slipBytes, slipSum := buildTestZip(t, map[string]string{
		"../evil.txt":                  "boom",
		"waifu2x-ncnn-vulkan.exe":      "exe",
		"models-cunet/scale2.0x.param": "p",
	})
	badBytes = slipBytes
	spec := mgr.catalog[EngineWaifu2x]
	spec.SHA256 = slipSum
	mgr.catalog[EngineWaifu2x] = spec

	if err := mgr.Install(context.Background(), EngineWaifu2x, nil); !errors.Is(err, ErrUnsafeArchive) {
		t.Fatalf("期望拒绝路径穿越 ErrUnsafeArchive，实际：%v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "evil.txt")); err == nil {
		t.Fatal("路径穿越文件竟被写出")
	}
}

func TestManagerSweepStale(t *testing.T) {
	root := t.TempDir()
	mgr := NewManager(root)
	oldDir := filepath.Join(root, ".stage-waifu2x-old")
	freshDir := filepath.Join(root, ".stage-waifu2x-fresh")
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
		t.Fatal("过期残留目录未被清理")
	}
	if _, err := os.Stat(freshDir); err != nil {
		t.Fatal("新建暂存目录不应被误删")
	}
}

func TestManagerRequiredFilesForDLLPlugin(t *testing.T) {
	goodZip, goodSum := buildTestZip(t, map[string]string{
		"onnxruntime.dll":                  "ort",
		"DirectML.dll":                     "dml",
		"onnxruntime_providers_shared.dll": "shared",
		"models/noise1_scale2x.onnx":       "onnx",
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
			ID:           EngineWaifu2xV3,
			Name:         "waifu2x-v3-directml",
			Version:      "v1",
			URL:          srv.URL,
			SHA256:       badSum,
			ArchiveBytes: int64(len(badZip)),
			RequiredFiles: []string{
				"onnxruntime.dll",
				"DirectML.dll",
				"onnxruntime_providers_shared.dll",
				"models/noise1_scale2x.onnx",
			},
			RequiredDirs: []string{"models"},
		},
	})

	if err := mgr.Install(context.Background(), EngineWaifu2xV3, nil); err == nil {
		t.Fatal("缺少 DirectML.dll 时应拒绝安装")
	}

	payload = goodZip
	spec := mgr.catalog[EngineWaifu2xV3]
	spec.SHA256 = goodSum
	spec.ArchiveBytes = int64(len(goodZip))
	mgr.catalog[EngineWaifu2xV3] = spec

	if err := mgr.Install(context.Background(), EngineWaifu2xV3, nil); err != nil {
		t.Fatalf("完整 DLL 插件安装失败：%v", err)
	}
	inst, ok := mgr.Installed(EngineWaifu2xV3)
	if !ok || inst.ExePath != "" || inst.SizeBytes == 0 {
		t.Fatalf("DLL 插件就绪信息异常：ok=%v inst=%+v", ok, inst)
	}
	// 删除模型文件后 Installed 应立刻感知失效。
	if err := os.Remove(filepath.Join(inst.Dir, "models", "noise1_scale2x.onnx")); err != nil {
		t.Fatal(err)
	}
	if _, ok := mgr.Installed(EngineWaifu2xV3); ok {
		t.Fatal("缺少必需模型文件后不应仍报告已安装")
	}
}

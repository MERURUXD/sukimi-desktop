package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/egoist/mygo/ui"
)

type stubUpscaleRunner struct {
	mu         sync.Mutex
	calls      []upscale.ModelID
	callsByKey map[string]int
	out        []byte
	err        error
}

func (r *stubUpscaleRunner) RunBatch(_ context.Context, model upscale.ModelID, items []upscale.BatchInput) (map[string][]byte, error) {
	r.mu.Lock()
	r.calls = append(r.calls, model)
	if r.callsByKey == nil {
		r.callsByKey = make(map[string]int)
	}
	for _, it := range items {
		r.callsByKey[it.ID]++
	}
	out := r.out
	err := r.err
	r.mu.Unlock()
	if err != nil {
		return nil, err
	}
	res := make(map[string][]byte, len(items))
	for _, it := range items {
		res[it.ID] = out
	}
	return res, nil
}

func (r *stubUpscaleRunner) keyCalls(k string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.callsByKey[k]
}

func encodeSolidPNG(w, h int, c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func makeTestEngineArchive(t *testing.T, exeName string, dirs []string) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	add(exeName, "dummy-exe")
	for _, d := range dirs {
		add(d+"/model.param", "dummy-model")
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

func testEngineSpecs(urlA, shaA string, sizeA int64, urlB, shaB string, sizeB int64) []upscale.EngineSpec {
	return []upscale.EngineSpec{
		{
			ID:           upscale.EngineWaifu2x,
			Name:         "waifu2x-ncnn-vulkan",
			Version:      "20250915",
			URL:          urlA,
			SHA256:       shaA,
			ArchiveBytes: sizeA,
			Executable:   "waifu2x-ncnn-vulkan.exe",
			RequiredDirs: []string{"models-cunet"},
		},
		{
			ID:           upscale.EngineRealCUGAN,
			Name:         "realcugan-ncnn-vulkan",
			Version:      "20220728",
			URL:          urlB,
			SHA256:       shaB,
			ArchiveBytes: sizeB,
			Executable:   "realcugan-ncnn-vulkan.exe",
			RequiredDirs: []string{"models-se", "models-pro"},
		},
	}
}

func installFakeEngines(t *testing.T, a *app, root string) {
	t.Helper()
	zipW, shaW := makeTestEngineArchive(t, "waifu2x-ncnn-vulkan.exe", []string{"models-cunet"})
	zipR, shaR := makeTestEngineArchive(t, "realcugan-ncnn-vulkan.exe", []string{"models-se", "models-pro"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/w.zip":
			_, _ = w.Write(zipW)
		case "/r.zip":
			_, _ = w.Write(zipR)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	specs := testEngineSpecs(srv.URL+"/w.zip", shaW, int64(len(zipW)), srv.URL+"/r.zip", shaR, int64(len(zipR)))
	mgr := upscale.NewManagerWith(root, srv.Client(), specs)
	for _, spec := range specs {
		if err := mgr.Install(context.Background(), spec.ID, nil); err != nil {
			t.Fatalf("预装假插件 %s 失败：%v", spec.ID, err)
		}
	}
	a.upscale.manager = mgr
	a.upscale.managerRoot = root
	a.upscale.autoManager = false
	a.refreshUpscaleInstalled()
}

func TestUpscaleConfigDefaultsAndOverrides(t *testing.T) {
	dir := t.TempDir()
	a := newApp(loadConfig(dir), nil, func(fn func()) { fn() })
	t.Cleanup(a.stop)

	if got := a.cfg.upscaleModelBW(); got != "" {
		t.Fatalf("默认黑白模型应为空，实际 %q", got)
	}
	if got := a.cfg.upscaleModelColor(); got != "" {
		t.Fatalf("默认彩色模型应为空，实际 %q", got)
	}
	if got := a.cfg.upscaleCacheLimit(); got != upscale.DefaultCacheLimit {
		t.Fatalf("默认缓存上限 = %d，期望 %d", got, upscale.DefaultCacheLimit)
	}

	a.setEnhance(enhanceAuto)
	a.setUpscaleModelBW(string(upscale.ModelRealCUGANPro))
	a.setUpscaleModelColor(string(upscale.ModelRealCUGANDenoise2x))
	a.cfg.UpscaleCacheLimitMB = 512
	a.saveConfig()

	reloaded := loadConfig(dir)
	if reloaded.readerEnhance() != enhanceAuto {
		t.Fatalf("重载后档位 = %q，期望 %q", reloaded.readerEnhance(), enhanceAuto)
	}
	if reloaded.upscaleModelBW() != upscale.ModelRealCUGANPro {
		t.Fatalf("重载后黑白模型 = %q，期望 %q", reloaded.upscaleModelBW(), upscale.ModelRealCUGANPro)
	}
	if reloaded.upscaleModelColor() != upscale.ModelRealCUGANDenoise2x {
		t.Fatalf("重载后彩色模型 = %q，期望 %q", reloaded.upscaleModelColor(), upscale.ModelRealCUGANDenoise2x)
	}
	if reloaded.upscaleCacheLimit() != 512<<20 {
		t.Fatalf("重载后缓存上限 = %d，期望 %d", reloaded.upscaleCacheLimit(), 512<<20)
	}

	// 传入未知模型应清回默认空值
	a.setUpscaleModelBW("nonexistent-model")
	if a.cfg.UpscaleModelBW != "" {
		t.Fatalf("未知模型应回退空串，实际 %q", a.cfg.UpscaleModelBW)
	}
	a.resetUpscaleModels()
	reloaded = loadConfig(dir)
	if reloaded.UpscaleModelBW != "" || reloaded.UpscaleModelColor != "" {
		t.Fatalf("恢复默认后模型字段未清空：bw=%q color=%q", reloaded.UpscaleModelBW, reloaded.UpscaleModelColor)
	}
}

func TestUpscaleEnhanceOptionsHideAIWithoutPlugins(t *testing.T) {
	noEngines := map[upscale.EngineID]bool{}
	opts := readerEnhanceOptionsFor(zh, noEngines, enhanceOff)
	for _, o := range opts {
		if isAIEnhance(o.value) {
			t.Fatalf("未装插件时不应展示 AI 档位：%q", o.value)
		}
	}

	// 已选 AI 档位但插件不在时保留当前值以便切换回其他项
	keepCur := readerEnhanceOptionsFor(zh, noEngines, enhanceAuto)
	if !slices.ContainsFunc(keepCur, func(o option) bool { return o.value == enhanceAuto }) {
		t.Fatal("当前选中 auto 时应保留 auto 选项避免选择框失配")
	}

	withOne := map[upscale.EngineID]bool{upscale.EngineWaifu2x: true}
	aiOpts := readerEnhanceOptionsFor(zh, withOne, enhanceOff)
	for _, want := range []string{enhanceAuto, enhanceAIBW, enhanceAIColor} {
		if !slices.ContainsFunc(aiOpts, func(o option) bool { return o.value == want }) {
			t.Fatalf("安装插件后缺少 AI 选项 %q", want)
		}
	}
}

func TestUpscaleReaderProgressiveSwapCacheHoldOAndLeave(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	cacheDir := t.TempDir()
	h.a.cacheRoot = cacheDir

	upscaledPNG := encodeSolidPNG(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})
	runner := &stubUpscaleRunner{out: upscaledPNG}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	h.until("第一页载入", func() bool { return h.a.reader.pages[0].image != nil })
	origAspect := h.a.reader.pages[0].aspect
	origWidth := h.a.reader.pages[0].width
	origRatio := h.a.reader.pages[0].orig

	h.click(zh.ReaderSettings())
	picker := zh.SettingsPickerAria(zh.ReaderEnhance(), zh.ReaderEnhanceOff())
	h.until("增强选择框", func() bool { return h.tt.HasText(picker) })
	pickMenu(h, picker, zh.ReaderEnhanceAuto())

	h.until("第一页完成 AI 超分", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaleDone && p.upscaled != nil
	})
	p0 := h.a.reader.pages[0]
	if p0.upscaleDecision.Kind != upscale.DecisionAI {
		t.Fatalf("期望路由到 AI 超分，实际 %+v", p0.upscaleDecision)
	}
	if p0.aspect != origAspect || p0.width != origWidth || p0.orig != origRatio {
		t.Fatalf("替换高分辨率位图不应改变原排版尺寸：aspect %.4f!=%.4f width %.1f!=%.1f", p0.aspect, origAspect, p0.width, origWidth)
	}
	if uw, uh := p0.upscaled.Size(); uw != 32 || uh != 48 {
		t.Fatalf("超分后位图尺寸 = %dx%d，期望 32x48", uw, uh)
	}
	wantStatus := zh.ReaderUpscaleStatusDone(upscaleModelLabel(zh, p0.upscaleDecision.Model))
	if !h.tt.HasText(wantStatus) {
		t.Fatalf("设置面板未显示实时超分状态 %q；文本 %q", wantStatus, h.tt.Texts())
	}

	// 关闭面板后按住 O 展示原图，松开恢复 AI 超分图
	h.tt.ClickAt(500, 400)
	h.until("面板关闭", func() bool { return h.a.reader.pop == popNone })
	h.tt.KeyDown(ui.KeyO)
	h.tt.Frame()
	if got := h.a.displayPageBitmap(h.a.reader.pages[0], h.a.activeEnhance()); got != h.a.reader.pages[0].image {
		t.Fatal("按住 O 期间应渲染原图位图")
	}
	h.tt.KeyUp(ui.KeyO)
	h.tt.Frame()
	if got := h.a.displayPageBitmap(h.a.reader.pages[0], h.a.activeEnhance()); got != h.a.reader.pages[0].upscaled {
		t.Fatal("松开 O 后应恢复 AI 超分位图")
	}

	// 切换档位后应直接命中第 1 页派生缓存，不再重复调用推理引擎
	p0Key := p0.upscaleKey
	if calls := runner.keyCalls(p0Key); calls != 1 {
		t.Fatalf("第 1 页首次超分期望推理 1 次，实际 %d 次", calls)
	}
	h.a.setEnhance(enhanceLanczos)
	h.a.setEnhance(enhanceAuto)
	h.until("切换档位后再次命中缓存", func() bool {
		return h.a.reader.pages[0].upscaled != nil
	})
	if calls := runner.keyCalls(p0Key); calls != 1 {
		t.Fatalf("切换档位后应命中派生缓存而非重新推理：key=%s calls=%d", p0Key, calls)
	}

	// 退出阅读器后清空缓存再重开阅读器：单调代数仍应推进并重新执行 AI 超分
	h.a.leaveReader()
	h.tt.Frame()
	if h.a.reader != nil {
		t.Fatal("退出阅读器后 reader 未清空")
	}
	h.a.clearUpscaleCache()

	h.until("回到详情页", func() bool { return h.a.detail != nil && h.tt.HasText("第 1 话") })
	h.click("第 1 话")
	h.until("重开阅读器后仍可 AI 超分", func() bool {
		return h.a.reader != nil && len(h.a.reader.pages) > 0 && h.a.reader.pages[0].upscaled != nil
	})
	if calls := runner.keyCalls(p0Key); calls != 2 {
		t.Fatalf("重开阅读器后应重新执行第 1 页超分：key=%s calls=%d", p0Key, calls)
	}
}

func TestSettingsUpscalePluginInstallUninstallModelMapAndCacheClear(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.cacheRoot = t.TempDir()

	zipW, shaW := makeTestEngineArchive(t, "waifu2x-ncnn-vulkan.exe", []string{"models-cunet"})
	zipR, shaR := makeTestEngineArchive(t, "realcugan-ncnn-vulkan.exe", []string{"models-se", "models-pro"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/w.zip":
			_, _ = w.Write(zipW)
		case "/r.zip":
			_, _ = w.Write(zipR)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	specs := testEngineSpecs(srv.URL+"/w.zip", shaW, int64(len(zipW)), srv.URL+"/r.zip", shaR, int64(len(zipR)))
	h.a.upscale.manager = upscale.NewManagerWith(h.a.upscalePluginRoot(), srv.Client(), specs)
	h.a.upscale.managerRoot = h.a.upscalePluginRoot()
	h.a.upscale.autoManager = false
	h.a.refreshUpscaleInstalled()

	// 预先写一条 AI 派生缓存，校验统计与一键清理
	if cache := h.a.upscaleCache(); cache != nil {
		if err := cache.Put("1_0_waifu2x-cunet_test", bytes.Repeat([]byte{1, 2, 3, 4}, 256)); err != nil {
			t.Fatal(err)
		}
		h.a.refreshUpscaleCacheUsage()
	}
	if h.a.upscale.cacheBytes == 0 {
		t.Fatal("写入派生缓存后 cacheBytes 不应为 0")
	}

	h.openSettings(zh.SettingsTabRead())
	installBtn := zh.SettingsUpscaleInstall(sizeText(zh, int64(len(zipW))))
	scrollInto(h, installBtn)
	h.click(installBtn)

	installedLabel := zh.SettingsUpscaleInstalled("20250915", sizeText(zh, h.a.upscale.sizes[upscale.EngineWaifu2x]))
	h.until("插件安装完成", func() bool {
		return h.a.upscaleInstalled()[upscale.EngineWaifu2x] && h.tt.HasText(zh.SettingsUpscaleUninstall())
	})
	_ = installedLabel

	// 安装后黑白默认模型选择可用，点击切换与恢复默认
	bwPicker := zh.SettingsPickerAria(zh.SettingsUpscaleModelBW(), zh.SettingsUpscaleModelAutoDefault())
	scrollInto(h, bwPicker)
	pickMenu(h, bwPicker, zh.SettingsUpscaleModelWaifu2xCunet())
	if got := savedConfig(h).upscaleModelBW(); got != upscale.ModelWaifu2xCunet {
		t.Fatalf("保存黑白默认模型失败：%q", got)
	}
	scrollInto(h, zh.SettingsUpscaleResetModels())
	h.click(zh.SettingsUpscaleResetModels())
	h.until("模型恢复默认", func() bool { return savedConfig(h).UpscaleModelBW == "" })

	// 一键清理 AI 派生缓存
	scrollInto(h, zh.SettingsUpscaleClearCache())
	h.click(zh.SettingsUpscaleClearCache())
	h.until("缓存已清理", func() bool { return h.a.upscale.cacheBytes == 0 })

	// 卸载已安装的插件
	scrollInto(h, zh.SettingsUpscaleUninstall())
	h.click(zh.SettingsUpscaleUninstall())
	h.until("插件已卸载", func() bool { return !h.a.upscaleInstalled()[upscale.EngineWaifu2x] })
}

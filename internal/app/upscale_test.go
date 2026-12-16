package app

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale"
	"github.com/egoist/mygo/ui"
)

type stubUpscaleRunner struct {
	mu         sync.Mutex
	calls      []upscale.ModelID
	callsByKey map[string]int
	out        image.Image
	err        error
}

func (r *stubUpscaleRunner) RunBatch(_ context.Context, model upscale.ModelID, items []upscale.BatchInput) (map[string]image.Image, error) {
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
	res := make(map[string]image.Image, len(items))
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

func solidImage(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func encodeSolidPNG(w, h int, c color.RGBA) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, solidImage(w, h, c)); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func makeTestDirectMLArchive(t *testing.T) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{
		"onnxruntime.dll",
		"DirectML.dll",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("dummy-" + name)); err != nil {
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

func makeTestAnimeSharpPayload() ([]byte, string) {
	raw := bytes.Repeat([]byte("animesharp-v4-onnx-"), 128)
	sum := sha256.Sum256(raw)
	return raw, hex.EncodeToString(sum[:])
}

func testEngineSpecs(urlBase, shaBase string, sizeBase int64, urlHQ, shaHQ string, sizeHQ int64) []upscale.EngineSpec {
	model := func(id upscale.EngineID, n int) upscale.EngineSpec {
		raw := make([]byte, n)
		sum := sha256.Sum256(raw)
		return upscale.EngineSpec{ID: id, RequiresEngine: upscale.EngineDirectML, URL: urlBase + "/" + string(id), SingleFile: "model.onnx", RequiredFiles: []string{"model.onnx"}, Version: "1", ArchiveBytes: int64(n), SHA256: hex.EncodeToString(sum[:])}
	}
	return []upscale.EngineSpec{
		{
			ID:           upscale.EngineDirectML,
			Name:         "sukimi-upscale-directml",
			Version:      "20261205-ort1.24.4",
			URL:          urlBase,
			SHA256:       shaBase,
			ArchiveBytes: sizeBase,
			RequiredFiles: []string{
				"onnxruntime.dll",
				"DirectML.dll",
			},
		},
		model(upscale.EngineSpan, 8192),
		model(upscale.EngineWaifu, 65536),
		{ID: upscale.EngineAnimeSharpV4,
			Name:           "2x-AnimeSharpV4-Fast-RCAN-PU",
			Version:        "20250107-op17",
			URL:            urlHQ,
			SHA256:         shaHQ,
			ArchiveBytes:   sizeHQ,
			SingleFile:     "models/animesharp_v4_fast_rcan_pu_2x.onnx",
			RequiredFiles:  []string{"models/animesharp_v4_fast_rcan_pu_2x.onnx"},
			RequiresEngine: upscale.EngineDirectML,
		},
	}
}

func installFakeEngines(t *testing.T, a *app, root string) {
	t.Helper()
	zipBase, shaBase := makeTestDirectMLArchive(t)
	rawHQ, shaHQ := makeTestAnimeSharpPayload()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/directml.zip/directml-span":
			w.Write(make([]byte, 8192))
		case "/directml.zip/directml-waifu":
			w.Write(make([]byte, 65536))
		case "/directml.zip":
			_, _ = w.Write(zipBase)
		case "/animesharp.onnx":
			_, _ = w.Write(rawHQ)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	specs := testEngineSpecs(srv.URL+"/directml.zip", shaBase, int64(len(zipBase)), srv.URL+"/animesharp.onnx", shaHQ, int64(len(rawHQ)))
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

	if got := a.cfg.upscaleModel(); got != upscale.ModelWaifu2xV3Art {
		t.Fatalf("默认模型应为 %q，实际 %q", upscale.ModelWaifu2xV3Art, got)
	}
	if a.cfg.UpscaleModel != "" {
		t.Fatalf("默认配置字段应为空，实际 %q", a.cfg.UpscaleModel)
	}
	if got := a.cfg.upscaleCacheLimit(); got != upscale.DefaultCacheLimit {
		t.Fatalf("默认缓存上限 = %d，期望 %d", got, upscale.DefaultCacheLimit)
	}

	a.setEnhance(enhanceAuto)
	a.setUpscaleModel(string(upscale.ModelIJaNaiV3SPAN))
	a.cfg.UpscaleCacheLimitMB = 512
	a.saveConfig()

	reloaded := loadConfig(dir)
	if reloaded.readerEnhance() != enhanceAuto {
		t.Fatalf("重载后档位 = %q，期望 %q", reloaded.readerEnhance(), enhanceAuto)
	}
	if reloaded.upscaleModel() != upscale.ModelIJaNaiV3SPAN {
		t.Fatalf("重载后模型 = %q，期望 %q", reloaded.upscaleModel(), upscale.ModelIJaNaiV3SPAN)
	}
	if reloaded.upscaleCacheLimit() != 512<<20 {
		t.Fatalf("重载后缓存上限 = %d，期望 %d", reloaded.upscaleCacheLimit(), 512<<20)
	}

	// 切换到极高画质档可持久化
	a.setUpscaleModel(string(upscale.ModelAnimeSharpV4))
	if got := loadConfig(dir).upscaleModel(); got != upscale.ModelAnimeSharpV4 {
		t.Fatalf("保存极高画质模型失败：%q", got)
	}

	// 传入未知模型或切回默认均衡档时应清回空串并回退默认 Waifu2x V3 Art
	a.setUpscaleModel("nonexistent-model")
	if a.cfg.UpscaleModel != "" || a.cfg.upscaleModel() != upscale.ModelWaifu2xV3Art {
		t.Fatalf("未知模型应回退默认：raw=%q effective=%q", a.cfg.UpscaleModel, a.cfg.upscaleModel())
	}
	a.setUpscaleModel(string(upscale.ModelIJaNaiV3SPAN))
	a.setUpscaleModel(string(upscale.ModelWaifu2xV3Art))
	if reloaded := loadConfig(dir); reloaded.UpscaleModel != "" || reloaded.upscaleModel() != upscale.ModelWaifu2xV3Art {
		t.Fatalf("切回默认模型应清空配置字段：raw=%q effective=%q", reloaded.UpscaleModel, reloaded.upscaleModel())
	}

	// 旧配置中的 ai_bw / ai_color 应平滑迁移为 ai
	for _, legacy := range []string{"ai_bw", "ai_color"} {
		c := &config{ReaderEnhance: legacy}
		if got := c.readerEnhance(); got != enhanceAI {
			t.Fatalf("旧配置 %q 应映射为 %q，实际 %q", legacy, enhanceAI, got)
		}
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

	// 仅装附加模型但未装基础 DirectML 引擎时仍隐藏 AI 档位
	onlyAddon := map[upscale.EngineID]bool{upscale.EngineAnimeSharpV4: true}
	for _, o := range readerEnhanceOptionsFor(zh, onlyAddon, enhanceOff) {
		if isAIEnhance(o.value) {
			t.Fatalf("缺少基础引擎时不应展示 AI 档位：%q", o.value)
		}
	}

	// 已选 AI 档位但插件不在时保留当前值以便切换回其他项
	keepCur := readerEnhanceOptionsFor(zh, noEngines, enhanceAuto)
	if !slices.ContainsFunc(keepCur, func(o option) bool { return o.value == enhanceAuto }) {
		t.Fatal("当前选中 auto 时应保留 auto 选项避免选择框失配")
	}

	withBase := map[upscale.EngineID]bool{upscale.EngineDirectML: true, upscale.EngineSpan: true, upscale.EngineWaifu: true}
	aiOpts := readerEnhanceOptionsFor(zh, withBase, enhanceOff)
	if len(aiOpts) != 4 {
		t.Fatalf("安装基础引擎后应有 4 个画面增强选项，实际 %d", len(aiOpts))
	}
	for _, want := range []string{enhanceOff, enhanceLanczos, enhanceAuto, enhanceAI} {
		if !slices.ContainsFunc(aiOpts, func(o option) bool { return o.value == want }) {
			t.Fatalf("安装插件后缺少画面增强选项 %q", want)
		}
	}
}

// 放大的页刚上屏、缓存还没写好时改裁边：按新设置重做手上的结果，不再推理一遍。
func TestUpscaleRelookBeforeCacheWriteSkipsInference(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	setForTest(t, &upscalePutImage, func(c *upscale.Cache, key string, img image.Image) error {
		<-release
		return c.PutImage(key, img)
	})
	// 目录先建：清理按后进先出，先放开写入、等调度器收尾，最后才删目录
	cacheRoot := t.TempDir()
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	t.Cleanup(open)
	h.a.cacheRoot = cacheRoot
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("第一页载入", func() bool { return h.a.reader.pages[0].image != nil })

	act(func() { h.a.setEnhance(enhanceAuto) })()
	// 缓存写入卡在门口，交付是一页接一页的：先放大完的那一页上屏，其余的排在它后面
	shown := -1
	h.until("一页放大上屏", func() bool {
		for i, p := range h.a.reader.pages {
			if p.upscaleDone && p.upscaled != nil {
				shown = i
				return true
			}
		}
		return false
	})
	key := h.a.reader.pages[shown].upscaleKey
	if h.a.upscale.unsavedOf(key) == nil {
		t.Fatal("缓存还没写好时没留着放大结果")
	}

	act(func() { h.a.setCrop(true) })()
	h.until("按新裁边重做", func() bool {
		p := h.a.reader.pages[shown]
		return p.upscaleDone && p.upscaled != nil && p.upscaleLook.crop
	})
	if calls := runner.keyCalls(key); calls != 1 {
		t.Fatalf("缓存写好之前改裁边又推理了：%d 次", calls)
	}

	open()
	h.until("写完缓存后放掉留着的结果", func() bool { return h.a.upscale.unsavedOf(key) == nil })
	if _, ok := h.a.upscaleCache().Get(key); !ok {
		t.Fatal("放大结果没写进缓存")
	}
}

// 放大的页刚上屏、缓存还没写好时切走增强档再切回：用手上的结果，不再推理一遍。
func TestUpscaleModeSwitchBeforeCacheWriteSkipsInference(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	setForTest(t, &upscalePutImage, func(c *upscale.Cache, key string, img image.Image) error {
		<-release
		return c.PutImage(key, img)
	})
	// 目录先建：清理按后进先出，先放开写入、等调度器收尾，最后才删目录
	cacheRoot := t.TempDir()
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	t.Cleanup(open)
	h.a.cacheRoot = cacheRoot
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("第一页载入", func() bool { return h.a.reader.pages[0].image != nil })

	act(func() { h.a.setEnhance(enhanceAuto) })()
	shown := -1
	h.until("一页放大上屏", func() bool {
		for i, p := range h.a.reader.pages {
			if p.upscaleDone && p.upscaled != nil {
				shown = i
				return true
			}
		}
		return false
	})
	key := h.a.reader.pages[shown].upscaleKey
	if h.a.upscale.unsavedOf(key) == nil {
		t.Fatal("缓存还没写好时没留着放大结果")
	}

	act(func() {
		h.a.setEnhance(enhanceLanczos)
		h.a.setEnhance(enhanceAuto)
	})()
	// 缓存写入卡住时交付也排在它后面：要是又排了推理，这一页要等写完才回得来
	h.until("缓存写好之前切回就重新上屏", func() bool {
		p := h.a.reader.pages[shown]
		return p.upscaleDone && p.upscaled != nil
	})

	open()
	h.until("写完缓存后放掉留着的结果", func() bool { return h.a.upscale.unsavedOf(key) == nil })
	h.until("其余页写完缓存", func() bool { return len(h.a.upscale.unsaved) == 0 })
	if calls := runner.keyCalls(key); calls != 1 {
		t.Fatalf("缓存写好之前切换增强档又推理了：%d 次", calls)
	}
}

// 换会话后旧会话还没写好的放大结果不能拿来用：新服务端同一章同一页的缓存未命中时要重新推理。
func TestUpscaleSessionResetDropsUnsavedResults(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	setForTest(t, &upscalePutImage, func(c *upscale.Cache, key string, img image.Image) error {
		<-release
		return c.PutImage(key, img)
	})
	cacheRoot, otherRoot := t.TempDir(), t.TempDir()
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	t.Cleanup(open)
	h.a.cacheRoot = cacheRoot
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("第一页载入", func() bool { return h.a.reader.pages[0].image != nil })

	act(func() { h.a.setEnhance(enhanceAuto) })()
	// 缓存写入卡在门口，交付一页接一页：先放大完的那一页上屏
	shown := -1
	h.until("一页放大上屏", func() bool {
		for i, p := range h.a.reader.pages {
			if p.upscaleDone && p.upscaled != nil {
				shown = i
				return true
			}
		}
		return false
	})
	key := h.a.reader.pages[shown].upscaleKey
	if len(h.a.upscale.unsaved) == 0 {
		t.Fatal("缓存还没写好时没留着放大结果")
	}

	// 模拟换到另一台缓存同样没写好的服务端：缓存句柄换新，阅读器里这一页重新排
	act(func() {
		h.a.resetUpscaleSession()
		// 新会话的缓存放在另一个目录：同一个目录的话旧写入放开后落下的 PNG 会被新会话正当命中
		u := &h.a.upscale
		u.cache = upscale.OpenCache(otherRoot, h.a.serverInstance())
		u.cacheRoot, u.cacheServer = h.a.upscaleCacheRoot(), h.a.serverInstance().Key()
		h.a.setEnhance(enhanceLanczos)
		h.a.setEnhance(enhanceAuto)
	})()
	// 交付排在卡住的写入后面，放开写入后新排的推理才回得来
	open()
	h.until("重新推理", func() bool { return runner.keyCalls(key) == 2 })
	h.until("写完缓存后放掉留着的结果", func() bool { return len(h.a.upscale.unsaved) == 0 })
}

// 旧缓存名下迟到的登记与注销碰不到新缓存的同键条目。
func TestUpscaleUnsavedScopedToCache(t *testing.T) {
	var u upscaleState
	oldCache, newCache := &upscale.Cache{}, &upscale.Cache{}
	oldImg, newImg := solidImage(1, 1, color.RGBA{A: 255}), solidImage(2, 2, color.RGBA{A: 255})
	u.cache = oldCache
	u.holdUnsaved(oldCache, "k", oldImg)
	u.cache = newCache
	if u.unsavedOf("k") != nil {
		t.Fatal("新缓存查到了旧缓存在写的结果")
	}
	u.holdUnsaved(oldCache, "k", oldImg) // 旧会话迟到的登记
	u.holdUnsaved(newCache, "k", newImg)
	u.dropUnsaved(oldCache, "k")
	u.dropUnsaved(oldCache, "k")
	if u.unsavedOf("k") != newImg {
		t.Fatal("旧缓存的注销删掉了新缓存的条目")
	}
	u.dropUnsaved(newCache, "k")
	if len(u.unsaved) != 0 || len(u.unsavedN) != 0 {
		t.Fatalf("登记与注销没有配平：%v %v", u.unsaved, u.unsavedN)
	}
}

// blockingImage 在编码读第一个像素时停住，直到 release 关闭；用来让缓存写入停在写锁里。
type blockingImage struct {
	image.Image
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingImage) At(x, y int) color.Color {
	b.once.Do(func() {
		close(b.entered)
		<-b.release
	})
	return b.Image.At(x, y)
}

// 清缓存要等在写的缓存写完，不能在界面线程上等。
func TestUpscaleClearCacheWaitsForWriteInBackground(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.cacheRoot = t.TempDir()
	cache := h.a.upscaleCache()
	if err := cache.PutImage("old", solidImage(4, 4, color.RGBA{A: 255})); err != nil {
		t.Fatal(err)
	}
	img := &blockingImage{Image: solidImage(4, 4, color.RGBA{A: 255}), entered: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	releaseWrite := func() { releaseOnce.Do(func() { close(img.release) }) }
	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		cache.PutImage("new", img)
	}()
	t.Cleanup(func() {
		releaseWrite()
		<-wrote
	})
	<-img.entered

	// promptly 超时会关 waitRelease 放开写入；没超时就由 stopHelper 关掉，两条路都等帮手退出
	waitRelease, helperDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(helperDone)
		<-waitRelease
		releaseWrite()
	}()
	stopHelper := func() {
		select {
		case <-waitRelease:
		default:
			close(waitRelease)
		}
		<-helperDone
	}
	t.Cleanup(stopHelper)
	promptly(t, "清缓存", waitRelease, act(h.a.clearUpscaleCache))
	stopHelper()
	<-wrote
	h.until("后台清完缓存", func() bool { return h.a.upscale.cacheKnown && h.a.upscale.cacheBytes == 0 })
	if _, ok := cache.Get("old"); ok {
		t.Fatal("清缓存后旧条目还在")
	}
}

// 退出时要等后台的清空缓存做完：点了清空马上退出，缓存不能删到一半就被丢下。
func TestUpscaleQuitWaitsForCacheClear(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.cacheRoot = t.TempDir()
	cache := h.a.upscaleCache()
	if err := cache.PutImage("old", solidImage(4, 4, color.RGBA{A: 255})); err != nil {
		t.Fatal(err)
	}
	// 一份写入停在写锁里，清空只能等它写完
	img := &blockingImage{Image: solidImage(4, 4, color.RGBA{A: 255}), entered: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	releaseWrite := func() { releaseOnce.Do(func() { close(img.release) }) }
	wrote := make(chan struct{})
	go func() {
		defer close(wrote)
		cache.PutImage("new", img)
	}()
	t.Cleanup(func() {
		releaseWrite()
		<-wrote
	})
	<-img.entered

	act(h.a.clearUpscaleCache)()
	var released atomic.Bool
	timerDone := make(chan struct{})
	go func() {
		defer close(timerDone)
		time.Sleep(100 * time.Millisecond)
		released.Store(true)
		releaseWrite()
	}()
	h.a.waitUpscale()
	waited := released.Load()
	<-timerDone
	if !waited {
		t.Fatal("退出没等后台清空缓存做完")
	}
	if _, ok := cache.Get("old"); ok {
		t.Fatal("退出前清空缓存没做完，旧条目还在")
	}
	<-wrote
	h.until("清空的回调回到界面线程", func() bool { return h.a.upscale.cacheKnown && h.a.upscale.cacheBytes == 0 })
}

// 后台查缓存刚未命中、回到界面线程之前这一页恰好写好缓存并从 unsaved 摘掉：要再查一次盘，不能再推理一遍。
func TestUpscaleLookupMissRacingCacheWriteSkipsInference(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	setForTest(t, &upscalePutImage, func(c *upscale.Cache, key string, img image.Image) error {
		<-release
		return c.PutImage(key, img)
	})
	var target atomic.Value
	missed, resume := make(chan struct{}), make(chan struct{})
	var missOnce, resumeOnce sync.Once
	doResume := func() { resumeOnce.Do(func() { close(resume) }) }
	setForTest(t, &upscaleCacheGet, func(c *upscale.Cache, key string) ([]byte, bool) {
		data, ok := c.Get(key)
		if want, _ := target.Load().(string); !ok && key == want {
			missOnce.Do(func() {
				close(missed)
				<-resume
			})
		}
		return data, ok
	})
	// 目录先建：清理按后进先出，先放开写入、等调度器收尾，最后才删目录
	cacheRoot := t.TempDir()
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	t.Cleanup(open)
	t.Cleanup(doResume)
	h.a.cacheRoot = cacheRoot
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("第一页载入", func() bool { return h.a.reader.pages[0].image != nil })

	act(func() { h.a.setEnhance(enhanceAuto) })()
	shown := -1
	h.until("一页放大上屏", func() bool {
		for i, p := range h.a.reader.pages {
			if p.upscaleDone && p.upscaled != nil {
				shown = i
				return true
			}
		}
		return false
	})
	key := h.a.reader.pages[shown].upscaleKey
	target.Store(key)

	// 切走再切回：这一页重新查盘，写入还卡着，查盘未命中后停住
	act(func() {
		h.a.setEnhance(enhanceLanczos)
		h.a.setEnhance(enhanceAuto)
	})()
	select {
	case <-missed:
	case <-time.After(10 * time.Second):
		t.Fatal("切回后没有重新查盘")
	}
	// 查盘与回到界面线程之间：写入放开，缓存写好，留着的结果摘掉
	open()
	h.until("写好缓存后摘掉留着的结果", func() bool { return h.a.upscale.unsavedOf(key) == nil })
	doResume()
	h.until("重新上屏", func() bool {
		p := h.a.reader.pages[shown]
		return p.upscaleDone && p.upscaled != nil
	})
	h.until("其余页写完缓存", func() bool { return len(h.a.upscale.unsaved) == 0 })
	if calls := runner.keyCalls(key); calls != 1 {
		t.Fatalf("查盘未命中后缓存才写好，又推理了：%d 次", calls)
	}
}

func TestUpscaleReaderProgressiveSwapCacheHoldOAndLeave(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	cacheDir := t.TempDir()
	h.a.cacheRoot = cacheDir

	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	h.until("第一页载入", func() bool { return h.a.reader.pages[0].image != nil })
	origAspect := h.a.reader.pages[0].aspect
	origWidth := h.a.reader.pages[0].width
	origRatio := h.a.reader.pages[0].orig

	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabPicture())
	picker := zh.SettingsPickerAria(zh.ReaderEnhance(), zh.ReaderEnhanceOff())
	h.until("增强选择框", func() bool { return h.tt.HasText(picker) })
	pickMenu(h, picker, zh.ReaderEnhanceAuto())

	h.until("第一页完成 AI 超分", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaleDone && p.upscaled != nil
	})
	p0 := h.a.reader.pages[0]
	if p0.upscaleDecision.Kind != upscale.DecisionAI || p0.upscaleDecision.Model != upscale.ModelWaifu2xV3Art {
		t.Fatalf("期望默认路由到 Waifu2x V3 Art，实际 %+v", p0.upscaleDecision)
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
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.until("面板关闭", func() bool { return h.a.reader.pop == popNone })
	h.tt.KeyPress(0, ui.KeyO)
	h.tt.Frame()
	if got := h.a.displayPageBitmap(h.a.reader.pages[0], h.a.activeEnhance()); got != h.a.reader.pages[0].image {
		t.Fatal("按住 O 期间应渲染原图位图")
	}
	h.tt.KeyUp(0, ui.KeyO)
	h.tt.Frame()
	if got := h.a.displayPageBitmap(h.a.reader.pages[0], h.a.activeEnhance()); got != h.a.reader.pages[0].upscaled {
		t.Fatal("松开 O 后应恢复 AI 超分位图")
	}

	// 切换档位后应直接命中第 1 页派生缓存，不再重复调用推理引擎
	p0Key := p0.upscaleKey
	if calls := runner.keyCalls(p0Key); calls != 1 {
		t.Fatalf("第 1 页首次超分期望推理 1 次，实际 %d 次", calls)
	}
	// 结果先换上屏，随后才写进缓存
	h.until("结果写进缓存", func() bool {
		_, ok := h.a.upscaleCache().Get(p0Key)
		return ok
	})
	h.a.setEnhance(enhanceLanczos)
	h.a.setEnhance(enhanceAuto)
	h.until("切换档位后再次命中缓存", func() bool {
		return h.a.reader.pages[0].upscaled != nil
	})
	if calls := runner.keyCalls(p0Key); calls != 1 {
		t.Fatalf("切换档位后应命中派生缓存而非重新推理：key=%s calls=%d", p0Key, calls)
	}

	// 退出阅读器后清空缓存再重开阅读器：单调代数仍应推进并重新执行 AI 超分
	act(h.a.leaveReader)()
	h.tt.Frame()
	if h.a.reader != nil {
		t.Fatal("退出阅读器后 reader 未清空")
	}
	act(h.a.clearUpscaleCache)()
	h.until("缓存清空", func() bool { _, ok := h.a.upscaleCache().Get(p0Key); return !ok })

	h.until("回到详情页", func() bool { return h.a.detail != nil && h.tt.HasText("第 1 话") })
	h.click("第 1 话")
	h.until("重开阅读器后仍可 AI 超分", func() bool {
		return h.a.reader != nil && len(h.a.reader.pages) > 0 && h.a.reader.pages[0].upscaled != nil
	})
	if calls := runner.keyCalls(p0Key); calls != 2 {
		t.Fatalf("重开阅读器后应重新执行第 1 页超分：key=%s calls=%d", p0Key, calls)
	}
}

func TestUpscaleTargetPxHLayouts(t *testing.T) {
	// 1000x2000（宽高比 0.5）页面在 1500x900 视口中：适应宽度与 100% 宽度长条均应得出约 3000px 显示高度，
	// 从而识别出需要 AI 超分，而非按视口高度 900px 误判为 HighRes。
	r := &reader{
		cfg: &config{},
		layout: layout{
			mode: "ltr",
			fit:  "width",
		},
		viewW: 1500,
		viewH: 900,
		zoom:  1,
		pages: []page{{aspect: 0.5, width: 1000}},
		index: 0,
	}
	if got := pageTargetPxH(r, 0, 1); got != 3000 {
		t.Fatalf("适应宽度显示高度 = %d，期望 3000", got)
	}
	dec := upscale.Route(upscale.RouteRequest{
		Mode:      upscale.ModeAuto,
		Profile:   upscale.ImageProfile{Width: 1000, Height: 2000},
		TargetH:   pageTargetPxH(r, 0, 1),
		Installed: map[upscale.EngineID]bool{upscale.EngineDirectML: true, upscale.EngineSpan: true, upscale.EngineWaifu: true},
	})
	if dec.Kind != upscale.DecisionAI {
		t.Fatalf("1000x2000 在 3000px 显示高度下应路由到 AI，实际 %+v", dec)
	}

	r.mode = "strip"
	r.stripWidth = 100
	if got := pageTargetPxH(r, 0, 1); got != 3000 {
		t.Fatalf("100%% 宽度长条显示高度 = %d，期望 3000", got)
	}
}

func TestUpscaleReevaluatesOnZoom(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.a.cacheRoot = t.TempDir()

	runner := &stubUpscaleRunner{out: solidImage(64, 96, color.RGBA{R: 50, G: 180, B: 120, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	h.until("第 1 页载入", func() bool { return h.a.reader.pages[0].image != nil })

	// 换上一张 1000x1500 原图：在当前视口（高 ~720-800px）下先判定为 ReasonHighRes
	bigData := encodeSolidPNG(1000, 1500, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	shown, err := processPage(bigData, h.a.reader.look)
	if err != nil {
		t.Fatal(err)
	}
	p0 := &h.a.reader.pages[0]
	p0.data, p0.image = bigData, shown.bmp
	p0.aspect, p0.width, p0.orig = float32(shown.w)/float32(shown.h), float32(shown.w), shown.orig

	h.a.setEnhance(enhanceAuto)
	h.until("高分图初始判定跳过 AI", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaleDone && p.upscaleDecision.Reason == upscale.ReasonHighRes
	})
	if h.a.reader.pages[0].upscaled != nil {
		t.Fatal("初始视口下不应触发 AI 超分")
	}

	// 放大页面至 3x，使目标渲染高度超过阈值后应自动重新评估并走 AI 超分
	act(func() { h.a.reader.zoomAt(h.a.reader.viewW/2, h.a.reader.viewH/2, 3.0) })()
	h.tt.Frame()
	h.until("放大后自动触发 AI 超分", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaled != nil && p.upscaleDecision.Kind == upscale.DecisionAI
	})
}

func TestUpscaleCorruptCacheFallsBackToInference(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.a.cacheRoot = t.TempDir()

	upscaled := solidImage(32, 48, color.RGBA{R: 40, G: 190, B: 220, A: 255})
	runner := &stubUpscaleRunner{out: upscaled}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	h.until("第 1 页载入", func() bool { return h.a.reader.pages[0].image != nil && len(h.a.reader.pages[0].data) > 0 })
	p0 := h.a.reader.pages[0]
	chID := h.a.reader.stepOf(p0).id
	hash := sha256.Sum256(p0.data)
	cache := h.a.upscaleCache()
	ckey := upscale.CacheKey(chID, p0.num, upscale.ModelWaifu2xV3Art, hash)
	if err := cache.Put(ckey, []byte("corrupt-truncated-image")); err != nil {
		t.Fatal(err)
	}

	h.a.setEnhance(enhanceAuto)
	h.until("损坏缓存退回推理并成功替换", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaled != nil && p.upscaleErr == nil
	})
	p0 = h.a.reader.pages[0]
	if runner.keyCalls(p0.upscaleKey) != 1 {
		t.Fatalf("命中损坏缓存时应回退推理 1 次，实际 %d", runner.keyCalls(p0.upscaleKey))
	}
	// 推理完成后应把有效结果写回缓存覆盖损坏文件
	h.until("写回缓存覆盖损坏项", func() bool {
		cached, ok := cache.Get(p0.upscaleKey)
		if !ok {
			return false
		}
		img, err := png.Decode(bytes.NewReader(cached))
		rgba, isRGBA := img.(*image.RGBA)
		return err == nil && isRGBA && bytes.Equal(rgba.Pix, upscaled.Pix)
	})
}

func TestSettingsUpscaleHiddenWhereUnsupported(t *testing.T) {
	setForTest(t, &upscaleSupported, false)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.cacheRoot = t.TempDir()
	h.openSettings(zh.SettingsTabRead())
	if !h.tt.HasText(zh.SettingsReaderEnhance()) {
		t.Fatal("阅读设置没打开")
	}
	if h.tt.HasText(zh.SettingsUpscaleSection()) {
		t.Error("不支持超分的系统上仍显示超分设置")
	}
}

func TestSettingsUpscalePluginInstallUninstallModelTiersAndCacheClear(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.cacheRoot = t.TempDir()

	zipBase, shaBase := makeTestDirectMLArchive(t)
	rawHQ, shaHQ := makeTestAnimeSharpPayload()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/directml.zip/directml-span":
			w.Write(make([]byte, 8192))
		case "/directml.zip/directml-waifu":
			w.Write(make([]byte, 65536))
		case "/directml.zip":
			_, _ = w.Write(zipBase)
		case "/animesharp.onnx":
			_, _ = w.Write(rawHQ)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	specs := testEngineSpecs(srv.URL+"/directml.zip", shaBase, int64(len(zipBase)), srv.URL+"/animesharp.onnx", shaHQ, int64(len(rawHQ)))
	h.a.upscale.manager = upscale.NewManagerWith(h.a.upscalePluginRoot(), srv.Client(), specs)
	h.a.upscale.managerRoot = h.a.upscalePluginRoot()
	h.a.upscale.autoManager = false
	h.a.refreshUpscaleInstalled()

	// 预先写一条 AI 派生缓存，校验统计与一键清理
	if cache := h.a.upscaleCache(); cache != nil {
		if err := cache.Put("1_0_waifu2x-v3-art_test", bytes.Repeat([]byte{1, 2, 3, 4}, 256)); err != nil {
			t.Fatal(err)
		}
		h.a.refreshUpscaleCacheUsage()
	}
	if h.a.upscale.cacheBytes == 0 {
		t.Fatal("写入派生缓存后 cacheBytes 不应为 0")
	}

	h.openSettings(zh.SettingsTabRead())

	// 首个模型含运行时，后续只下载所选模型。
	install := func(id upscale.EngineID, size int64) {
		t.Helper()
		btn := zh.SettingsUpscaleInstall(sizeText(zh, size))
		scrollInto(h, btn)
		h.click(btn)
		h.until("模型已安装", func() bool { return h.a.upscaleInstalled()[id] && h.tt.HasText(zh.SettingsUpscaleUninstall()) })
	}
	install(upscale.EngineSpan, int64(len(zipBase))+8192)
	if !h.a.upscaleInstalled()[upscale.EngineDirectML] || h.a.upscaleInstalled()[upscale.EngineWaifu] || h.tt.HasText(zh.SettingsUpscaleModel()) {
		t.Fatal("首次安装应仅含轻量模型和运行时")
	}
	install(upscale.EngineWaifu, 65536)
	// 2. 安装后模型档位选择出现，支持在轻量档与默认均衡档之间切换
	if !h.tt.HasText(zh.SettingsUpscaleModelHint()) {
		t.Fatal("应显示模型作用范围")
	}
	modelPicker := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelWaifu2xV3ArtDefault())
	scrollInto(h, modelPicker)
	pickMenu(h, modelPicker, zh.SettingsUpscaleModelIJaNaiV3SPAN())
	if got := savedConfig(h).upscaleModel(); got != upscale.ModelIJaNaiV3SPAN {
		t.Fatalf("切换轻量模型失败：%q", got)
	}

	// 3. 按需下载第三档极高画质模型（单文件 ONNX）并切换到该档
	installHQBtn := zh.SettingsUpscaleInstall(sizeText(zh, int64(len(rawHQ))))
	scrollInto(h, installHQBtn)
	h.click(installHQBtn)
	h.until("极高画质模型安装完成", func() bool {
		return h.a.upscaleInstalled()[upscale.EngineAnimeSharpV4]
	})

	modelPickerLite := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelIJaNaiV3SPAN())
	scrollInto(h, modelPickerLite)
	pickMenu(h, modelPickerLite, zh.SettingsUpscaleModelAnimeSharpV4())
	if got := savedConfig(h).upscaleModel(); got != upscale.ModelAnimeSharpV4 {
		t.Fatalf("切换极高画质模型失败：%q", got)
	}

	// 切回默认均衡档时配置字段清空
	modelPickerHQ := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelAnimeSharpV4())
	scrollInto(h, modelPickerHQ)
	pickMenu(h, modelPickerHQ, zh.SettingsUpscaleModelWaifu2xV3ArtDefault())
	if got := savedConfig(h); got.UpscaleModel != "" || got.upscaleModel() != upscale.ModelWaifu2xV3Art {
		t.Fatalf("切回默认均衡档失败：raw=%q effective=%q", got.UpscaleModel, got.upscaleModel())
	}

	// 4. 一键清理 AI 派生缓存
	scrollInto(h, zh.SettingsUpscaleClearCache())
	h.click(zh.SettingsUpscaleClearCache())
	h.until("缓存已清理", func() bool { return h.a.upscale.cacheBytes == 0 })

	// 5. 卸载插件
	scrollInto(h, zh.SettingsUpscaleUninstall())
	h.click(zh.SettingsUpscaleUninstall())
	h.until("轻量已卸载", func() bool {
		return !h.a.upscaleInstalled()[upscale.EngineSpan] && h.a.upscaleInstalled()[upscale.EngineDirectML]
	})
}

func TestSettingsCoreMLInstallsAndSwitchesModels(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.cacheRoot = t.TempDir()

	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	model := func(id upscale.EngineID, size int) upscale.EngineSpec {
		data := bytes.Repeat([]byte{1}, size)
		sum := sha256.Sum256(data)
		path := "models/" + string(id) + ".onnx"
		mux.HandleFunc("/"+path, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) })
		return upscale.EngineSpec{
			ID: id, Version: "test", URL: srv.URL + "/" + path,
			SHA256: hex.EncodeToString(sum[:]), ArchiveBytes: int64(size),
			SingleFile: path, RequiredFiles: []string{path},
		}
	}
	span := model(upscale.EngineCoreML, 1024)
	waifu := model(upscale.EngineCoreMLWaifu, 1<<20)
	h.a.upscale.manager = upscale.NewManagerWith(h.a.upscalePluginRoot(), srv.Client(), []upscale.EngineSpec{span, waifu})
	h.openSettings(zh.SettingsTabRead())
	if !h.tt.HasText(zh.SettingsUpscaleModelIJaNaiV3SPAN()) || !h.tt.HasText(zh.SettingsUpscaleModelWaifu2xV3Art()) ||
		!h.tt.HasText(zh.SettingsUpscaleEngineCoreMLWaifuHint()) || h.tt.HasText(zh.SettingsUpscaleModelAnimeSharpV4()) {
		t.Fatal("Core ML 设置应显示两款独立模型和首次编译提示")
	}
	install := func(spec upscale.EngineSpec) {
		t.Helper()
		button := zh.SettingsUpscaleInstall(sizeText(zh, spec.ArchiveBytes))
		scrollInto(h, button)
		h.click(button)
		h.until("模型下载完成", func() bool {
			return h.a.upscaleInstalled()[spec.ID] && h.tt.HasText(zh.SettingsUpscaleUninstall())
		})
	}
	install(waifu)
	if h.tt.HasText(zh.SettingsUpscaleModel()) {
		t.Fatal("仅安装 Waifu2x 时无需显示选择器")
	}
	enhance := zh.SettingsPickerAria(zh.SettingsReaderEnhance(), zh.ReaderEnhanceOff())
	scrollInto(h, enhance)
	pickMenu(h, enhance, zh.ReaderEnhanceAuto())
	if savedConfig(h).readerEnhance() != enhanceAuto {
		t.Fatal("仅安装 Waifu2x 时应能开启自动增强")
	}
	install(span)
	if h.tt.HasText(zh.SettingsUpscaleModelHint()) {
		t.Fatal("Core ML 不应提示安装第三档模型")
	}
	picker := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelWaifu2xV3ArtDefault())
	scrollInto(h, picker)
	pickMenu(h, picker, zh.SettingsUpscaleModelIJaNaiV3SPAN())
	if got := savedConfig(h).upscaleModel(); got != upscale.ModelIJaNaiV3SPAN {
		t.Fatalf("切换至 SPAN 后保存的模型为 %q", got)
	}
	spanPicker := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelIJaNaiV3SPAN())
	pickMenu(h, spanPicker, zh.SettingsUpscaleModelWaifu2xV3ArtDefault())
	if got := savedConfig(h).UpscaleModel; got != "" {
		t.Fatalf("切回 Waifu2x 后应恢复默认值，实际为 %q", got)
	}
	act(func() { h.a.uninstallEngine(waifu.ID) })()
	h.until("Waifu2x 已卸载", func() bool { return !h.a.upscaleInstalled()[waifu.ID] })
	if !h.a.upscaleInstalled()[span.ID] || h.tt.HasText(zh.SettingsUpscaleModel()) {
		t.Fatal("卸载 Waifu2x 后应保留 SPAN 并隐藏选择器")
	}
	scrollInto(h, zh.SettingsUpscaleUninstall())
	h.click(zh.SettingsUpscaleUninstall())
	h.until("SPAN 已卸载", func() bool {
		return !h.a.upscaleInstalled()[span.ID] && h.tt.HasText(zh.SettingsUpscaleInstall(sizeText(zh, span.ArchiveBytes)))
	})
}

func TestUpscaleCoreMLReaderModel(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	h.a.upscale.runner = &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{A: 255})}
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabPicture())
	pickMenu(h, zh.SettingsPickerAria(zh.ReaderEnhance(), zh.ReaderEnhanceOff()), zh.ReaderEnhanceAI())
	shows := func(label string) {
		t.Helper()
		h.until(label, func() bool { return h.tt.HasExactText(zh.ReaderUpscaleStatusDone(label)) })
	}
	shows(zh.SettingsUpscaleModelWaifu2xV3Art())
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreML: true}
	act(h.a.syncReaderUpscale)()
	shows(zh.SettingsUpscaleModelIJaNaiV3SPAN())
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreML: true, upscale.EngineCoreMLWaifu: true}
	act(h.a.syncReaderUpscale)()
	shows(zh.SettingsUpscaleModelWaifu2xV3Art())
	act(func() { h.a.setUpscaleModel(string(upscale.ModelIJaNaiV3SPAN)) })()
	shows(zh.SettingsUpscaleModelIJaNaiV3SPAN())
}

func TestUpscaleModelOptionsTiers(t *testing.T) {
	if opts := upscaleModelOptions(zh, nil); len(opts) != 0 {
		t.Fatalf("未装插件时不应有模型选项，实际 %d", len(opts))
	}
	onlyAddon := map[upscale.EngineID]bool{upscale.EngineAnimeSharpV4: true}
	if opts := upscaleModelOptions(zh, onlyAddon); len(opts) != 0 {
		t.Fatalf("仅装附加模型缺少基础引擎时不应有可用模型，实际 %d", len(opts))
	}

	onlyBase := map[upscale.EngineID]bool{upscale.EngineDirectML: true, upscale.EngineSpan: true, upscale.EngineWaifu: true}
	baseOpts := upscaleModelOptions(zh, onlyBase)
	if len(baseOpts) != 2 ||
		baseOpts[0].value != string(upscale.ModelIJaNaiV3SPAN) ||
		baseOpts[1].value != string(upscale.ModelWaifu2xV3Art) ||
		baseOpts[1].label != zh.SettingsUpscaleModelWaifu2xV3ArtDefault() {
		t.Fatalf("已安装轻量和均衡时应提供两档：%#v", baseOpts)
	}

	both := map[upscale.EngineID]bool{
		upscale.EngineDirectML: true, upscale.EngineSpan: true, upscale.EngineWaifu: true,
		upscale.EngineAnimeSharpV4: true,
	}
	allOpts := upscaleModelOptions(zh, both)
	if len(allOpts) != 3 ||
		allOpts[0].value != string(upscale.ModelIJaNaiV3SPAN) ||
		allOpts[1].value != string(upscale.ModelWaifu2xV3Art) ||
		allOpts[2].value != string(upscale.ModelAnimeSharpV4) {
		t.Fatalf("全装时应提供完整三档：%#v", allOpts)
	}
}

func TestUpscaleStripPrioritizesEveryVisiblePage(t *testing.T) {
	h := stripHarness(t, 12, 400, 100)
	r := h.a.reader
	h.until("多页可见", func() bool { first, last := r.shownRange(); return last > first })
	first, last := r.shownRange()
	for i := first; i <= last; i++ {
		if p := pageUpscalePriority(first, last, i); p != 0 {
			t.Fatalf("visible page %d has priority %d", i, p)
		}
	}
	if pageUpscalePriority(first, last, last+1) != 1 || pageUpscalePriority(first, last, first-1) <= pageUpscalePriority(first, last, last+2) {
		t.Fatal("incorrect preload order")
	}
}

type readerGateRunner struct {
	started chan string
	allow   chan struct{}
	output  image.Image
}

func (g *readerGateRunner) RunBatch(ctx context.Context, _ upscale.ModelID, items []upscale.BatchInput) (map[string]image.Image, error) {
	out := make(map[string]image.Image)
	for _, it := range items {
		select {
		case g.started <- it.ID:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case <-g.allow:
			out[it.ID] = g.output
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return out, nil
}

func TestUpscaleReaderJumpPreemptsAndRetainsCompletedPage(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	r := h.a.reader
	h.until("三张原图", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil && r.pages[2].image != nil })
	gate := &readerGateRunner{started: make(chan string, 12), allow: make(chan struct{}, 1), output: solidImage(32, 48, color.RGBA{A: 255})}
	h.a.upscale.runner = gate
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	defer h.a.closeUpscale()
	act(func() { h.a.setEnhance(enhanceAI) })()
	h.until("三页排队", func() bool {
		return r.pages[0].upscaleKey != "" && r.pages[1].upscaleKey != "" && r.pages[2].upscaleKey != ""
	})
	waitStart := func(i int) {
		t.Helper()
		h.until("等待目标页推理", func() bool {
			for len(gate.started) > 0 {
				if <-gate.started == r.pages[i].upscaleKey {
					return true
				}
			}
			return false
		})
	}
	waitStart(0)
	act(func() { h.a.show(2) })()
	waitStart(2)
	gate.allow <- struct{}{}
	h.until("跳转页先显示", func() bool { return r.pages[2].upscaled != nil })
	shown := r.pages[2].upscaled
	act(func() { h.a.show(1) })()
	waitStart(1)
	gate.allow <- struct{}{}
	h.until("回翻页显示", func() bool { return r.pages[1].upscaled != nil })
	act(func() { h.a.show(2) })()
	if r.pages[2].upscaled != shown || r.pages[2].upscalePending {
		t.Fatal("已完成页应保留位图，无需重新排队")
	}
}

// slowStopRunner 模拟收尾很慢的执行器：推理不理会取消、Close 与 StopEngine 都要等 release，
// 和真实子进程在取消宽限期、关闭等待里耗掉的几秒一样。
type slowStopRunner struct {
	release chan struct{}
	started chan struct{}
	closed  atomic.Bool
	mu      sync.Mutex
	order   []string
}

func (r *slowStopRunner) RunBatch(_ context.Context, _ upscale.ModelID, items []upscale.BatchInput) (map[string]image.Image, error) {
	r.started <- struct{}{}
	<-r.release
	out := make(map[string]image.Image)
	for _, it := range items {
		out[it.ID] = solidImage(4, 4, color.RGBA{A: 255})
	}
	return out, nil
}

func (r *slowStopRunner) Close() {
	<-r.release
	r.mark("close")
	r.closed.Store(true)
}

func (r *slowStopRunner) StopEngine(upscale.EngineID) {
	<-r.release
	r.mark("stop")
}

func (r *slowStopRunner) mark(s string) {
	r.mu.Lock()
	r.order = append(r.order, s)
	r.mu.Unlock()
}

func (r *slowStopRunner) marks() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.order)
}

// promptly 在另一个协程里跑界面线程上的调用，超时就判失败（先放开执行器，免得卡住整个测试）。
func promptly(t *testing.T, what string, release chan struct{}, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		close(release)
		<-done
		t.Fatalf("%s在界面线程上等执行器收尾", what)
	}
}

func TestUpscaleSessionSwitchClosesRunnerInBackground(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })

	runner := &slowStopRunner{release: make(chan struct{}), started: make(chan struct{}, 1)}
	h.a.upscale.runner = runner
	var delivered atomic.Int32
	h.a.upscaleScheduler().Submit(upscale.Job{Key: "k", Generation: h.a.upscale.gen, Data: []byte("x"), Model: upscale.ModelWaifu2xV3Art,
		OnDone: func(image.Image, error) { delivered.Add(1) }})
	<-runner.started

	promptly(t, "换会话", runner.release, h.a.resetSession)
	if h.a.upscale.sched != nil || len(h.a.upscale.retiring) != 1 {
		t.Fatalf("旧调度器应摘下并在后台关闭：sched=%v retiring=%d", h.a.upscale.sched, len(h.a.upscale.retiring))
	}

	close(runner.release)
	waited := make(chan struct{})
	go func() {
		h.a.waitUpscale()
		close(waited)
	}()
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("后台关闭没有结束")
	}
	if !runner.closed.Load() {
		t.Fatal("执行器没有关闭")
	}
	if n := delivered.Load(); n != 0 {
		t.Fatalf("关闭后旧会话的结果不应再回调：%d 次", n)
	}
}

func TestUpscaleUninstallStopsWorkerInBackground(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.cacheRoot = t.TempDir()
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	runner := &slowStopRunner{release: make(chan struct{}), started: make(chan struct{}, 1)}
	h.a.upscale.runner = runner
	h.a.upscaleScheduler()
	// 先换一次会话留下一个后台关闭中的执行器：卸载要等它放开插件文件再动手。
	promptly(t, "换会话", runner.release, h.a.resetSession)

	promptly(t, "卸载插件", runner.release, func() { h.a.uninstallEngine(upscale.EngineSpan) })
	if !h.a.upscale.removing[upscale.EngineSpan] || !h.a.upscaleInstalled()[upscale.EngineSpan] {
		t.Fatal("卸载应在后台进行，期间标记为卸载中")
	}
	h.a.startEngineInstall(upscale.EngineAnimeSharpV4)
	if len(h.a.upscale.installing) != 0 {
		t.Fatal("卸载中不应再开始安装")
	}

	close(runner.release)
	h.until("卸载完成", func() bool {
		return !h.a.upscale.removing[upscale.EngineSpan] && !h.a.upscaleInstalled()[upscale.EngineSpan]
	})
	if got := runner.marks(); !slices.Equal(got, []string{"close", "stop"}) {
		t.Fatalf("应先等旧执行器关完再停子进程、删文件：%v", got)
	}
}

// 退出时要等后台卸载做完：卸载在后台跑，退出若不等它，删插件就半途被丢下了。
func TestUpscaleQuitWaitsForBackgroundUninstall(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("书库", func() bool { return h.tt.HasText("虚构作品 1") })
	h.a.cacheRoot = t.TempDir()
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	runner := &slowStopRunner{release: make(chan struct{}), started: make(chan struct{}, 1)}
	h.a.upscale.runner = runner
	h.a.upscaleScheduler()
	promptly(t, "换会话", runner.release, h.a.resetSession)
	promptly(t, "卸载插件", runner.release, func() { h.a.uninstallEngine(upscale.EngineSpan) })

	quit := make(chan struct{})
	go func() {
		defer close(quit)
		h.a.closeUpscale()
	}()
	select {
	case <-quit:
		t.Fatal("卸载还没做完，退出就不等了")
	case <-time.After(100 * time.Millisecond):
	}
	close(runner.release)
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		t.Fatal("卸载做完后退出仍在等")
	}
	if _, ok := h.a.upscaleManager().Installed(upscale.EngineSpan); ok {
		t.Fatal("退出前卸载应已删掉插件")
	}
}

// 卸载进行中阅读器不派新推理：否则新拉起的执行器会占住正要删除的插件文件。
func TestUpscaleReaderStopsSchedulingDuringUninstall(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	r := h.a.reader
	h.until("三张原图", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil && r.pages[2].image != nil })
	h.a.upscale.runner = &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{A: 255})}
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	defer h.a.closeUpscale()
	h.a.upscale.removing = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	act(func() { h.a.setEnhance(enhanceAI) })()
	// 先定路线再派推理：等第 1 页要么排进推理，要么定成不走 AI
	h.until("第 1 页定下路线", func() bool { return r.pages[0].upscaleKey != "" || r.pages[0].upscaleDone })
	h.settle()
	for i := range r.pages {
		if r.pages[i].upscaleKey != "" {
			t.Fatalf("卸载中第 %d 页仍派了推理", i)
		}
	}
	if h.a.upscale.sched != nil {
		t.Fatal("卸载中不应建调度器")
	}
	act(func() {
		delete(h.a.upscale.removing, upscale.EngineCoreMLWaifu)
		h.a.syncReaderUpscale()
	})()
	h.until("卸载结束后照常排队", func() bool { return r.pages[0].upscaleKey != "" })
}

// 超分输出与裁边、滤镜无关：推理途中改了观感，在途那页照常跑完，按新设置处理后显示，不取消重跑。
func TestUpscaleLookChangeKeepsInFlightInference(t *testing.T) {
	h := readerHarness(t, "ltr", 2, "第 1 话 · 已读")
	r := h.a.reader
	h.until("三张原图", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil && r.pages[2].image != nil })
	gate := &readerGateRunner{started: make(chan string, 12), allow: make(chan struct{}, 4), output: solidImage(32, 48, color.RGBA{R: 200, G: 40, B: 40, A: 255})}
	h.a.upscale.runner = gate
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	defer h.a.closeUpscale()
	act(func() { h.a.setEnhance(enhanceAI) })()
	h.until("第一页开始推理", func() bool {
		return r.pages[0].upscaleKey != "" && len(gate.started) > 0 && <-gate.started == r.pages[0].upscaleKey
	})
	key := r.pages[0].upscaleKey
	act(func() { h.a.setFilters(100, 0, true, false) })()
	if !r.look.gray {
		t.Fatal("灰度应已生效")
	}
	gate.allow <- struct{}{}
	h.until("第一页按新设置显示超分图", func() bool {
		p := r.pages[0]
		return p.upscaled != nil && p.upscaleLook == r.look
	})
	if w, h := r.pages[0].upscaled.Size(); w != 32 || h != 48 || !r.pages[0].upscaleLook.gray {
		t.Fatalf("超分图应是推理输出按新设置（灰度）处理的结果：%dx%d %+v", w, h, r.pages[0].upscaleLook)
	}
	for len(gate.started) > 0 {
		if id := <-gate.started; id == key {
			t.Fatal("改观感不应取消在途推理再从头跑一遍")
		}
	}
}

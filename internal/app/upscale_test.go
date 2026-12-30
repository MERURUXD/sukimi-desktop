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
	"os"
	"path/filepath"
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
			t.Fatalf("Preinstall fake plugin %s: %v", spec.ID, err)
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
		t.Fatalf("Default model should be %q, got %q", upscale.ModelWaifu2xV3Art, got)
	}
	if a.cfg.UpscaleModel != "" {
		t.Fatalf("Default config field should be empty, got %q", a.cfg.UpscaleModel)
	}
	if got := a.cfg.upscaleCacheLimit(); got != upscale.DefaultCacheLimit {
		t.Fatalf("Default cache limit = %d, want %d", got, upscale.DefaultCacheLimit)
	}

	a.setEnhance(enhanceAuto)
	a.setUpscaleModel(string(upscale.ModelIJaNaiV3SPAN))
	a.cfg.UpscaleCacheLimitMB = 512
	a.saveConfig()

	reloaded := loadConfig(dir)
	if reloaded.readerEnhance() != enhanceAuto {
		t.Fatalf("Reloaded quality tier = %q, want %q", reloaded.readerEnhance(), enhanceAuto)
	}
	if reloaded.upscaleModel() != upscale.ModelIJaNaiV3SPAN {
		t.Fatalf("Reloaded model = %q, want %q", reloaded.upscaleModel(), upscale.ModelIJaNaiV3SPAN)
	}
	if reloaded.upscaleCacheLimit() != 512<<20 {
		t.Fatalf("Reloaded cache limit = %d, want %d", reloaded.upscaleCacheLimit(), 512<<20)
	}

	// Persist the highest-quality selection.
	a.setUpscaleModel(string(upscale.ModelAnimeSharpV4))
	if got := loadConfig(dir).upscaleModel(); got != upscale.ModelAnimeSharpV4 {
		t.Fatalf("Saving the highest-quality model failed: %q", got)
	}

	// An unknown model or switching back to balanced clears the field and falls back to Waifu2x V3 Art.
	a.setUpscaleModel("nonexistent-model")
	if a.cfg.UpscaleModel != "" || a.cfg.upscaleModel() != upscale.ModelWaifu2xV3Art {
		t.Fatalf("Unknown model should fall back to the default: raw=%q effective=%q", a.cfg.UpscaleModel, a.cfg.upscaleModel())
	}
	a.setUpscaleModel(string(upscale.ModelIJaNaiV3SPAN))
	a.setUpscaleModel(string(upscale.ModelWaifu2xV3Art))
	if reloaded := loadConfig(dir); reloaded.UpscaleModel != "" || reloaded.upscaleModel() != upscale.ModelWaifu2xV3Art {
		t.Fatalf("Returning to the default model should clear the config field: raw=%q effective=%q", reloaded.UpscaleModel, reloaded.upscaleModel())
	}

	// Migrate old ai_bw and ai_color configurations to ai without disturbing the setting.
	for _, legacy := range []string{"ai_bw", "ai_color"} {
		c := &config{ReaderEnhance: legacy}
		if got := c.readerEnhance(); got != enhanceAI {
			t.Fatalf("Legacy config %q should map to %q, got %q", legacy, enhanceAI, got)
		}
	}
}

func TestUpscaleEnhanceOptionsHideAIWithoutPlugins(t *testing.T) {
	noEngines := map[upscale.EngineID]bool{}
	opts := readerEnhanceOptionsFor(zh, noEngines, enhanceOff)
	for _, o := range opts {
		if isAIEnhance(o.value) {
			t.Fatalf("AI quality tiers should be hidden without plugins: %q", o.value)
		}
	}

	// Installing only supplemental models without the base DirectML engine must leave AI levels hidden.
	onlyAddon := map[upscale.EngineID]bool{upscale.EngineAnimeSharpV4: true}
	for _, o := range readerEnhanceOptionsFor(zh, onlyAddon, enhanceOff) {
		if isAIEnhance(o.value) {
			t.Fatalf("AI quality tiers should be hidden without the base engine: %q", o.value)
		}
	}

	// If the plugin is gone while AI is selected, preserve the current value so the user can switch to another option.
	keepCur := readerEnhanceOptionsFor(zh, noEngines, enhanceAuto)
	if !slices.ContainsFunc(keepCur, func(o option) bool { return o.value == enhanceAuto }) {
		t.Fatal("Keep the auto option when it is selected so the picker retains a matching option")
	}

	withBase := map[upscale.EngineID]bool{upscale.EngineDirectML: true, upscale.EngineSpan: true, upscale.EngineWaifu: true}
	aiOpts := readerEnhanceOptionsFor(zh, withBase, enhanceOff)
	if len(aiOpts) != 4 {
		t.Fatalf("Expected 4 image enhancement options after installing the base engine, got %d", len(aiOpts))
	}
	for _, want := range []string{enhanceOff, enhanceLanczos, enhanceAuto, enhanceAI} {
		if !slices.ContainsFunc(aiOpts, func(o option) bool { return o.value == want }) {
			t.Fatalf("Image enhancement option %q is missing after plugin installation", want)
		}
	}
}

// Changing cropping after upscale output appears but before it is cached must reprocess the in-memory output without a new inference.
func TestUpscaleRelookBeforeCacheWriteSkipsInference(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	setForTest(t, &upscalePutImage, func(c *upscale.Cache, key string, img image.Image) error {
		<-release
		return c.PutImage(key, img)
	})
	// Create the directory first. Cleanup is LIFO so it releases the writer, joins the scheduler, then removes the directory.
	cacheRoot := t.TempDir()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	t.Cleanup(open)
	h.a.cacheRoot = cacheRoot
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })

	act(func() { h.a.setEnhance(enhanceAuto) })()
	// Block the cache write at the gate. Results deliver serially: the first finished page appears and other pages queue behind it.
	shown := -1
	h.until("One upscaled page displayed", func() bool {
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
		t.Fatal("The upscaled result was not held until the cache write finished")
	}

	act(func() { h.a.setCrop(true) })()
	h.until("Image updated with the new edge crop", func() bool {
		p := h.a.reader.pages[shown]
		return p.upscaleDone && p.upscaled != nil && p.upscaleLook.crop
	})
	if calls := runner.keyCalls(key); calls != 1 {
		t.Fatalf("Changing crop reran inference before the cache write finished: %d runs", calls)
	}

	open()
	h.until("Retained result released after cache write", func() bool { return h.a.upscale.unsavedOf(key) == nil })
	if _, ok := h.a.upscaleCache().Get(key); !ok {
		t.Fatal("Upscaled result was not written to the cache")
	}
}

// If the user switches out of the enhancement level and back while the first cache write is pending, reuse the available output without a new inference.
func TestUpscaleModeSwitchBeforeCacheWriteSkipsInference(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	setForTest(t, &upscalePutImage, func(c *upscale.Cache, key string, img image.Image) error {
		<-release
		return c.PutImage(key, img)
	})
	// Create the directory first. Cleanup is LIFO so it releases the writer, joins the scheduler, then removes the directory.
	cacheRoot := t.TempDir()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	t.Cleanup(open)
	h.a.cacheRoot = cacheRoot
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })

	act(func() { h.a.setEnhance(enhanceAuto) })()
	shown := -1
	h.until("One upscaled page displayed", func() bool {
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
		t.Fatal("The upscaled result was not held until the cache write finished")
	}

	act(func() {
		h.a.setEnhance(enhanceLanczos)
		h.a.setEnhance(enhanceAuto)
	})()
	// Delivery queues behind the blocked cache write. If another inference was scheduled, its result cannot return until the write finishes.
	h.until("Image displayed again after switching back before cache write", func() bool {
		p := h.a.reader.pages[shown]
		return p.upscaleDone && p.upscaled != nil
	})

	open()
	h.until("Retained result released after cache write", func() bool { return h.a.upscale.unsavedOf(key) == nil })
	h.until("Remaining pages saved to cache", func() bool { return len(h.a.upscale.unsaved) == 0 })
	if calls := runner.keyCalls(key); calls != 1 {
		t.Fatalf("Switching enhancement tiers reran inference before the cache write finished: %d runs", calls)
	}
}

// An unsaved result from the old session must not satisfy a miss for the same chapter and page on a different server; infer again.
func TestUpscaleSessionResetDropsUnsavedResults(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	open := func() { once.Do(func() { close(release) }) }
	setForTest(t, &upscalePutImage, func(c *upscale.Cache, key string, img image.Image) error {
		<-release
		return c.PutImage(key, img)
	})
	cacheRoot, otherRoot := t.TempDir(), t.TempDir()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	t.Cleanup(open)
	h.a.cacheRoot = cacheRoot
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })

	act(func() { h.a.setEnhance(enhanceAuto) })()
	// Block the cache write at the gate. Delivery proceeds one page at a time, and the first finished page appears.
	shown := -1
	h.until("One upscaled page displayed", func() bool {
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
		t.Fatal("The upscaled result was not held until the cache write finished")
	}

	// Simulate switching servers with neither cache populated: replace the cache handle and reschedule the page in the reader.
	act(func() {
		h.a.resetUpscaleSession()
		// Use a different directory for the new session. In the same directory, the new session could legitimately find the PNG when the old write is released.
		u := &h.a.upscale
		u.cache = upscale.OpenCache(otherRoot, h.a.serverInstance())
		u.cacheRoot, u.cacheServer = h.a.upscaleCacheRoot(), h.a.serverInstance().Key()
		h.a.setEnhance(enhanceLanczos)
		h.a.setEnhance(enhanceAuto)
	})()
	// Delivery queues behind the blocked write; release it before the newly scheduled inference can return.
	open()
	h.until("inference run again", func() bool { return runner.keyCalls(key) == 2 })
	h.until("Retained result released after cache write", func() bool { return len(h.a.upscale.unsaved) == 0 })
}

// Late registration and cleanup on the old cache instance cannot affect the same key on the new one.
func TestUpscaleUnsavedScopedToCache(t *testing.T) {
	var u upscaleState
	oldCache, newCache := &upscale.Cache{}, &upscale.Cache{}
	oldImg, newImg := solidImage(1, 1, color.RGBA{A: 255}), solidImage(2, 2, color.RGBA{A: 255})
	u.cache = oldCache
	u.holdUnsaved(oldCache, "k", oldImg)
	u.cache = newCache
	if u.unsavedOf("k") != nil {
		t.Fatal("The new cache found a result still being written to the old cache")
	}
	u.holdUnsaved(oldCache, "k", oldImg) // Deliver the old session's late registration.
	u.holdUnsaved(newCache, "k", newImg)
	u.dropUnsaved(oldCache, "k")
	u.dropUnsaved(oldCache, "k")
	if u.unsavedOf("k") != newImg {
		t.Fatal("Unregistering from the old cache removed an entry from the new cache")
	}
	u.dropUnsaved(newCache, "k")
	if len(u.unsaved) != 0 || len(u.unsavedN) != 0 {
		t.Fatalf("Unbalanced registration and unregistration: %v %v", u.unsaved, u.unsavedN)
	}
}

// blockingImage blocks its first pixel read until release closes, allowing a cache write to pause with its lock held.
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

// Clearing must wait for the active write, but never on the UI thread.
func TestUpscaleClearCacheWaitsForWriteInBackground(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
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

	// On promptly timeout, close waitRelease to unblock writing. Otherwise stopHelper closes it; both paths join the helper.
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
	promptly(t, "clear cache", waitRelease, act(h.a.clearUpscaleCache))
	stopHelper()
	<-wrote
	h.until("Background cache clear complete", func() bool { return !h.a.upscale.cacheClearing && h.a.upscale.cacheBytes == 0 })
	if _, ok := cache.Get("old"); ok {
		t.Fatal("Old entries remained after clearing the cache")
	}
}

// Exit must wait for background cache clearing; do not abandon a partially deleted cache after the user clicks Clear and immediately quits.
func TestUpscaleQuitWaitsForCacheClear(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
	cache := h.a.upscaleCache()
	if err := cache.PutImage("old", solidImage(4, 4, color.RGBA{A: 255})); err != nil {
		t.Fatal(err)
	}
	// Hold one write inside its lock so clearing has to wait for it.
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
		t.Fatal("Quit did not wait for the background cache clear")
	}
	if _, ok := cache.Get("old"); ok {
		t.Fatal("Cache clear did not finish before quitting; old entries remain")
	}
	<-wrote
	h.until("Cache-clear callback on the UI thread", func() bool { return !h.a.upscale.cacheClearing && h.a.upscale.cacheBytes == 0 })
}

// If a background lookup misses but the page is saved and leaves unsaved before the UI callback, recheck disk rather than rerun inference.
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
	// Create the directory first. LIFO cleanup unblocks writes and joins the scheduler before removing it.
	cacheRoot := t.TempDir()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	t.Cleanup(open)
	t.Cleanup(doResume)
	h.a.cacheRoot = cacheRoot
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })

	act(func() { h.a.setEnhance(enhanceAuto) })()
	shown := -1
	h.until("One upscaled page displayed", func() bool {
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

	// Switch away and back. The page starts a new disk lookup, misses while the write is blocked, and pauses.
	act(func() {
		h.a.setEnhance(enhanceLanczos)
		h.a.setEnhance(enhanceAuto)
	})()
	select {
	case <-missed:
	case <-time.After(10 * time.Second):
		t.Fatal("Switching back did not perform a fresh disk lookup")
	}
	// Between the disk lookup and the UI callback, release the write so the cache is saved and the in-memory result is unregistered.
	open()
	h.until("Retained result removed after cache write", func() bool { return h.a.upscale.unsavedOf(key) == nil })
	doResume()
	h.until("shown again", func() bool {
		p := h.a.reader.pages[shown]
		return p.upscaleDone && p.upscaled != nil
	})
	h.until("Remaining pages saved to cache", func() bool { return len(h.a.upscale.unsaved) == 0 })
	if calls := runner.keyCalls(key); calls != 1 {
		t.Fatalf("A disk miss followed by cache write triggered another inference: %d runs", calls)
	}
	// Lookups for the other pages still read upscaleCacheGet; finish them before cleanup restores it.
	h.until("background lookups finished", func() bool { return h.a.inflight.Load() == 0 })
}

func TestUpscaleReaderProgressiveSwapCacheHoldOAndLeave(t *testing.T) {
	heavyTest(t)
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	cacheDir := t.TempDir()
	h.useCacheRoot(cacheDir)

	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 30, G: 210, B: 90, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	h.until("first page loaded", func() bool { return h.a.reader.pages[0].image != nil })
	origAspect := h.a.reader.pages[0].aspect
	origWidth := h.a.reader.pages[0].width
	origRatio := h.a.reader.pages[0].orig

	h.click(zh.ReaderSettings())
	panelTab(h, zh.ReaderTabPicture())
	picker := zh.SettingsPickerAria(zh.ReaderEnhance(), zh.ReaderEnhanceOff())
	h.until("upscaling selector", func() bool { return h.tt.HasText(picker) })
	pickMenu(h, picker, zh.ReaderEnhanceAuto())

	h.until("AI upscaling complete for the first page", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaleDone && p.upscaled != nil
	})
	p0 := h.a.reader.pages[0]
	if p0.upscaleDecision.Kind != upscale.DecisionAI || p0.upscaleDecision.Model != upscale.ModelWaifu2xV3Art {
		t.Fatalf("Expected Waifu2x V3 Art as the default route, got %+v", p0.upscaleDecision)
	}
	if p0.aspect != origAspect || p0.width != origWidth || p0.orig != origRatio {
		t.Fatalf("Swapping in a high-resolution bitmap should not alter the original layout dimensions: aspect %.4f!=%.4f width %.1f!=%.1f", p0.aspect, origAspect, p0.width, origWidth)
	}
	if uw, uh := p0.upscaled.Size(); uw != 32 || uh != 48 {
		t.Fatalf("Upscaled bitmap dimensions = %dx%d, want 32x48", uw, uh)
	}
	wantStatus := zh.ReaderUpscaleStatusDone(upscaleModelLabel(zh, p0.upscaleDecision.Model))
	if !h.tt.HasText(wantStatus) {
		t.Fatalf("Settings panel is missing live upscaling status %q; text %q", wantStatus, h.tt.Texts())
	}

	// After closing the panel, hold O to show the original; release it to restore the AI-upscaled image.
	h.tt.ClickAt(ui.Point{X: 500, Y: 400})
	h.until("panel closed", func() bool { return h.a.reader.pop == popNone })
	h.tt.KeyPress(0, ui.KeyO)
	h.tt.Frame()
	if got := h.a.displayPageBitmap(h.a.reader.pages[0], h.a.activeEnhance()); got != h.a.reader.pages[0].image {
		t.Fatal("Holding O should render the original bitmap")
	}
	h.tt.KeyUp(0, ui.KeyO)
	h.tt.Frame()
	if got := h.a.displayPageBitmap(h.a.reader.pages[0], h.a.activeEnhance()); got != h.a.reader.pages[0].upscaled {
		t.Fatal("Releasing O should restore the AI-upscaled bitmap")
	}

	// Switching levels should hit derived cache for page 1 without invoking inference again.
	p0Key := p0.upscaleKey
	if calls := runner.keyCalls(p0Key); calls != 1 {
		t.Fatalf("Initial upscaling of page 1 should run inference once, got %d runs", calls)
	}
	// Display the result before writing it to the cache.
	h.until("Result written to cache", func() bool {
		_, ok := h.a.upscaleCache().Get(p0Key)
		return ok
	})
	h.a.setEnhance(enhanceLanczos)
	h.a.setEnhance(enhanceAuto)
	h.until("Another cache hit after switching tiers", func() bool {
		return h.a.reader.pages[0].upscaled != nil
	})
	if calls := runner.keyCalls(p0Key); calls != 1 {
		t.Fatalf("Switching tiers should hit the derived cache rather than rerun inference: key=%s calls=%d", p0Key, calls)
	}

	// Clear the cache after closing the reader. Reopening must advance the monotonic generation and run AI upscaling again.
	act(h.a.leaveReader)()
	h.tt.Frame()
	if h.a.reader != nil {
		t.Fatal("Closing the reader did not clear reader state")
	}
	h.a.clearUpscaleCache()
	h.until("Cache clear complete", func() bool { return !h.a.upscale.cacheClearing })

	h.until("return to the detail page", func() bool { return h.a.detail != nil && h.tt.HasText("第 1 话") })
	h.click("第 1 话")
	h.until("AI upscaling still works after reopening the reader", func() bool {
		return h.a.reader != nil && len(h.a.reader.pages) > 0 && h.a.reader.pages[0].upscaled != nil
	})
	if calls := runner.keyCalls(p0Key); calls != 2 {
		t.Fatalf("Reopening the reader should rerun page 1 upscaling: key=%s calls=%d", p0Key, calls)
	}
}

func TestUpscaleTargetPxHLayouts(t *testing.T) {
	// A 1000x2000 page displayed in a 1500x900 viewport has a target height near 3000 px for fit-width and 100 percent strip width.
	// Evaluate AI eligibility from that target height instead of mistaking the 900 px viewport height for HighRes.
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
		t.Fatalf("Fit Width display height = %d, want 3000", got)
	}
	dec := upscale.Route(upscale.RouteRequest{
		Mode:      upscale.ModeAuto,
		Profile:   upscale.ImageProfile{Width: 1000, Height: 2000},
		TargetH:   pageTargetPxH(r, 0, 1),
		Installed: map[upscale.EngineID]bool{upscale.EngineDirectML: true, upscale.EngineSpan: true, upscale.EngineWaifu: true},
	})
	if dec.Kind != upscale.DecisionAI {
		t.Fatalf("A 1000x2000 image displayed at 3000px high should use AI upscaling, got %+v", dec)
	}

	r.mode = "strip"
	r.stripWidth = 100
	if got := pageTargetPxH(r, 0, 1); got != 3000 {
		t.Fatalf("100%%-width strip display height = %d, want 3000", got)
	}
}

func TestUpscaleReevaluatesOnZoom(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.useCacheRoot(t.TempDir())

	runner := &stubUpscaleRunner{out: solidImage(64, 96, color.RGBA{R: 50, G: 180, B: 120, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	h.until("Page 1 loaded", func() bool { return h.a.reader.pages[0].image != nil })

	// Load a 1000x1500 original. At the current viewport height (about 720–800 px), start with ReasonHighRes.
	bigData := encodeSolidPNG(1000, 1500, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	shown, err := processPage(bigData, h.a.reader.look)
	if err != nil {
		t.Fatal(err)
	}
	p0 := &h.a.reader.pages[0]
	p0.data, p0.image = bigData, shown.bmp
	p0.aspect, p0.width, p0.orig = float32(shown.w)/float32(shown.h), float32(shown.w), shown.orig

	h.a.setEnhance(enhanceAuto)
	h.until("AI upscaling skipped initially for the high-resolution image", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaleDone && p.upscaleDecision.Reason == upscale.ReasonHighRes
	})
	if h.a.reader.pages[0].upscaled != nil {
		t.Fatal("The initial viewport should not trigger AI upscaling")
	}

	// Zoom to 3×. Once the target render height exceeds the threshold, evaluate again and use AI.
	act(func() { h.a.reader.zoomAt(h.a.reader.viewW/2, h.a.reader.viewH/2, 3.0) })()
	h.tt.Frame()
	h.until("AI upscaling triggered automatically after zooming in", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaled != nil && p.upscaleDecision.Kind == upscale.DecisionAI
	})
}

func TestUpscaleCorruptCacheFallsBackToInference(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.useCacheRoot(t.TempDir())

	upscaled := solidImage(32, 48, color.RGBA{R: 40, G: 190, B: 220, A: 255})
	runner := &stubUpscaleRunner{out: upscaled}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	h.until("Page 1 loaded", func() bool { return h.a.reader.pages[0].image != nil && len(h.a.reader.pages[0].data) > 0 })
	p0 := h.a.reader.pages[0]
	chID := h.a.reader.stepOf(p0).id
	hash := sha256.Sum256(p0.data)
	cache := h.a.upscaleCache()
	ckey := upscale.CacheKey(chID, p0.num, upscale.ModelWaifu2xV3Art, hash)
	if err := cache.Put(ckey, []byte("corrupt-truncated-image")); err != nil {
		t.Fatal(err)
	}

	h.a.setEnhance(enhanceAuto)
	h.until("Corrupt cache entry replaced after inference fallback", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaled != nil && p.upscaleErr == nil
	})
	p0 = h.a.reader.pages[0]
	if runner.keyCalls(p0.upscaleKey) != 1 {
		t.Fatalf("A corrupt cache hit should fall back to one inference run, got %d", runner.keyCalls(p0.upscaleKey))
	}
	// A valid inference result must overwrite the corrupt cache file.
	h.until("Corrupt cache entry overwritten", func() bool {
		cached, ok := cache.Get(p0.upscaleKey)
		if !ok {
			return false
		}
		img, err := png.Decode(bytes.NewReader(cached))
		rgba, isRGBA := img.(*image.RGBA)
		return err == nil && isRGBA && bytes.Equal(rgba.Pix, upscaled.Pix)
	})
}

// Trimming after a saved page and clearing from Settings share one lock. While a clear is in flight, skip that trim.
// Do not delete unrelated server entries based on the pre-clear total or make display wait for the clear.
func TestUpscalePageTrimSkipsWhileClearing(t *testing.T) {
	g := &ioGate{}
	setForTest(t, &upscaleCacheClear, func(c *upscale.Cache) error { g.wait(); return c.Clear() })
	// Register the temporary directory before the harness so cleanup stops the scheduler and drains in-flight saves before deleting it.
	dir := t.TempDir()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.useCacheRoot(dir)
	joinCacheWorkers(t, h, g)
	h.a.cfg.UpscaleCacheLimitMB = 1
	h.a.upscale.runner = &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 40, G: 190, B: 220, A: 255})}
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	// Another server's cache alone exceeds the limit, so trimming to that limit removes it first.
	other := filepath.Join(h.a.cacheRoot, "upscale-cache", "other-server", "old")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, make([]byte, 2<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(other, old, old); err != nil {
		t.Fatal(err)
	}
	h.until("Page 1 loaded", func() bool { return h.a.reader.pages[0].image != nil && len(h.a.reader.pages[0].data) > 0 })

	g.shut()
	h.a.clearUpscaleCache()
	h.until("clear started", func() bool { return g.arrived.Load() == 1 })
	h.a.setEnhance(enhanceAuto)
	h.until("Upscaled page displayed during cache clear", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaled != nil && p.upscaleErr == nil
	})
	if got := h.a.upscaleCache().Usage(); got != 0 {
		t.Fatalf("Wrote %d bytes while the cache was clearing", got)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("Trimming after a page save during cache clear deleted another server's cache entry: %v", err)
	}
	g.open()
	h.until("clear completed", func() bool { return h.a.inflight.Load() == 0 && !h.a.upscale.cacheClearing })
}

// If a page is saved while a Settings trim owns the lock, the scan may already have passed its directory. Schedule a follow-up trim against the current limit.
// Page display does not wait for that trim.
func TestUpscalePageTrimRetriesAfterBusyLock(t *testing.T) {
	g := &ioGate{}
	var mu sync.Mutex
	var trimmed []int64
	setForTest(t, &upscaleCacheTrim, func(root string, limit int64) {
		mu.Lock()
		trimmed = append(trimmed, limit)
		mu.Unlock()
		g.wait()
	})
	calls := func() []int64 {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(trimmed)
	}
	dir := t.TempDir()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.useCacheRoot(dir)
	joinCacheWorkers(t, h, g)
	runner := &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 40, G: 190, B: 220, A: 255})}
	h.a.upscale.runner = runner
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	h.until("Page 1 loaded", func() bool { return h.a.reader.pages[0].image != nil && len(h.a.reader.pages[0].data) > 0 })

	g.shut()
	h.a.setUpscaleCacheLimit(1)
	h.until("Settings-initiated cache trim started", func() bool { return len(calls()) == 1 })
	h.a.setEnhance(enhanceAuto)
	h.until("Upscaled page displayed during cache trim", func() bool {
		p := h.a.reader.pages[0]
		return p.upscaled != nil && p.upscaleErr == nil
	})
	h.until("all upscaling jobs finished", func() bool {
		for _, p := range h.a.reader.pages {
			if p.upscalePending {
				return false
			}
		}
		return h.a.upscale.saves > 0 && len(h.a.upscale.unsaved) == 0
	})
	if got := calls(); len(got) != 1 {
		t.Fatalf("Saving a page should not trim while the lock is held: %v", got)
	}
	g.open()
	h.until("follow-up cropping completed", func() bool { return h.a.inflight.Load() == 0 && !h.a.cacheJobsActive() })
	mb := int64(1 << 20)
	if got := calls(); !slices.Equal(got, []int64{1 * mb, 1 * mb}) {
		t.Fatalf("Page save could not acquire the lock and failed to retry trimming to the current limit afterward: %v", got)
	}
}

// If the reader opens during a background clear, completion updates usage without resetting that new reader.
func TestUpscaleClearKeepsReaderOpenedMeanwhile(t *testing.T) {
	g := &ioGate{}
	setForTest(t, &upscaleCacheClear, func(c *upscale.Cache) error {
		g.wait()
		err := c.Clear()
		if err != nil {
			t.Errorf("Cache clear failed: %v", err)
		}
		return err
	})
	dir := t.TempDir()
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.useCacheRoot(dir)
	joinCacheWorkers(t, h, g)
	h.a.upscale.runner = &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{R: 40, G: 190, B: 220, A: 255})}
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	act(func() { h.a.leaveReader() })()
	if h.a.reader != nil {
		t.Fatal("Did not leave the reader")
	}

	g.shut()
	h.a.clearUpscaleCache()
	h.until("clear started", func() bool { return g.arrived.Load() == 1 })
	h.a.setEnhance(enhanceAuto)
	h.openReader("虚构作品 2", zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	h.until("Upscaled page visible in the newly opened reader", func() bool {
		r := h.a.reader
		return r != nil && len(r.pages) > 0 && r.pages[0].upscaled != nil && r.pages[0].upscaleErr == nil
	})
	r, gen := h.a.reader, h.a.upscale.gen
	rev := r.upscaleRev
	g.open()
	h.until("clear completed", func() bool { return h.a.inflight.Load() == 0 && !h.a.upscale.cacheClearing })
	if h.a.reader != r || h.a.upscale.gen != gen || r.upscaleRev != rev || r.pages[0].upscaled == nil {
		t.Fatal("Finishing the cache clear reset the reader opened during the clear")
	}
}

func TestSettingsUpscaleHiddenWhereUnsupported(t *testing.T) {
	setForTest(t, &upscaleSupported, false)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
	h.openSettings(zh.SettingsTabRead())
	if !h.tt.HasText(zh.SettingsReaderEnhance()) {
		t.Fatal("Reading settings did not open")
	}
	if h.tt.HasText(zh.SettingsUpscaleSection()) {
		t.Error("Upscaling settings were visible on an unsupported system")
	}
}

func TestSettingsUpscalePluginInstallUninstallModelTiersAndCacheClear(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())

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

	// Seed one AI-derived cache entry to check usage and one-click clear.
	if cache := h.a.upscaleCache(); cache != nil {
		if err := cache.Put("1_0_waifu2x-v3-art_test", bytes.Repeat([]byte{1, 2, 3, 4}, 256)); err != nil {
			t.Fatal(err)
		}
		h.a.refreshUpscaleCacheUsage()
	}
	h.until("Usage accounted for the derived cache write", func() bool { return h.a.upscale.cacheBytes != 0 })

	h.openSettings(zh.SettingsTabRead())

	// The first model includes the runtime. Subsequent installs download only the selected model.
	install := func(id upscale.EngineID, size int64) {
		t.Helper()
		btn := zh.SettingsUpscaleInstall(sizeText(zh, size))
		scrollInto(h, btn)
		h.click(btn)
		h.until("model installed", func() bool { return h.a.upscaleInstalled()[id] && h.tt.HasText(zh.SettingsUpscaleUninstall()) })
	}
	install(upscale.EngineSpan, int64(len(zipBase))+8192)
	if !h.a.upscaleInstalled()[upscale.EngineDirectML] || h.a.upscaleInstalled()[upscale.EngineWaifu] || h.tt.HasText(zh.SettingsUpscaleModel()) {
		t.Fatal("First installation should include only the lightweight model and runtime")
	}
	install(upscale.EngineWaifu, 65536)
	// After installation, show model tiers and allow switching from light to default balanced.
	modelTip := zh.SettingsTipAria(zh.SettingsUpscaleModel())
	if h.tt.HasText(zh.SettingsUpscaleModelHint()) {
		t.Fatal("Model scope hint should be collapsed inside its info tip")
	}
	scrollInto(h, modelTip)
	h.click(modelTip)
	h.until("model scope tip shown", func() bool { return h.tt.HasText(zh.SettingsUpscaleModelHint()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("model scope tip closed", func() bool { return !settingTipOpen("upscale-model") })
	modelPicker := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelWaifu2xV3ArtDefault())
	scrollInto(h, modelPicker)
	pickMenu(h, modelPicker, zh.SettingsUpscaleModelIJaNaiV3SPAN())
	if got := savedConfig(h).upscaleModel(); got != upscale.ModelIJaNaiV3SPAN {
		t.Fatalf("Switching to the lightweight model failed: %q", got)
	}

	// Download the optional highest-quality model (one ONNX file) and select it.
	installHQBtn := zh.SettingsUpscaleInstall(sizeText(zh, int64(len(rawHQ))))
	scrollInto(h, installHQBtn)
	h.click(installHQBtn)
	h.until("Highest-quality model installation complete", func() bool {
		return h.a.upscaleInstalled()[upscale.EngineAnimeSharpV4]
	})

	modelPickerLite := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelIJaNaiV3SPAN())
	scrollInto(h, modelPickerLite)
	pickMenu(h, modelPickerLite, zh.SettingsUpscaleModelAnimeSharpV4())
	if got := savedConfig(h).upscaleModel(); got != upscale.ModelAnimeSharpV4 {
		t.Fatalf("Switching to the highest-quality model failed: %q", got)
	}

	// Switching to default balanced clears the configuration field.
	modelPickerHQ := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelAnimeSharpV4())
	scrollInto(h, modelPickerHQ)
	pickMenu(h, modelPickerHQ, zh.SettingsUpscaleModelWaifu2xV3ArtDefault())
	if got := savedConfig(h); got.UpscaleModel != "" || got.upscaleModel() != upscale.ModelWaifu2xV3Art {
		t.Fatalf("Switching back to the default balanced tier failed: raw=%q effective=%q", got.UpscaleModel, got.upscaleModel())
	}

	// Clear the AI-derived cache in one action.
	scrollInto(h, zh.SettingsUpscaleCacheUsage())
	clickUpscaleClear(h)
	h.until("cache cleared", func() bool { return h.a.upscale.cacheBytes == 0 })

	// Uninstall the plugin.
	scrollInto(h, zh.SettingsUpscaleUninstall())
	h.click(zh.SettingsUpscaleUninstall())
	h.until("lightweight model uninstalled", func() bool {
		return !h.a.upscaleInstalled()[upscale.EngineSpan] && h.a.upscaleInstalled()[upscale.EngineDirectML]
	})
}

func TestSettingsCoreMLInstallsAndSwitchesModels(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())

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
		h.tt.HasText(zh.SettingsUpscaleEngineCoreMLWaifuHint()) || h.tt.HasText(zh.SettingsUpscaleModelAnimeSharpV4()) {
		t.Fatal("Core ML settings should show two separate models with the compilation notice inside the info tip")
	}
	waifuTip := zh.SettingsTipAria(zh.SettingsUpscaleModelWaifu2xV3Art())
	scrollInto(h, waifuTip)
	h.click(waifuTip)
	h.until("coreml compilation notice shown inside tip", func() bool { return h.tt.HasText(zh.SettingsUpscaleEngineCoreMLWaifuHint()) })
	h.tt.Key(0, ui.KeyEscape)
	h.until("coreml tip closed", func() bool { return !settingTipOpen("upscale-engine-coreml-waifu") })
	install := func(spec upscale.EngineSpec) {
		t.Helper()
		button := zh.SettingsUpscaleInstall(sizeText(zh, spec.ArchiveBytes))
		scrollInto(h, button)
		h.click(button)
		h.until("Model downloaded", func() bool {
			return h.a.upscaleInstalled()[spec.ID] && h.tt.HasText(zh.SettingsUpscaleUninstall())
		})
	}
	install(waifu)
	if h.tt.HasText(zh.SettingsUpscaleModel()) {
		t.Fatal("The picker should be hidden when only Waifu2x is installed")
	}
	enhance := zh.SettingsPickerAria(zh.SettingsReaderEnhance(), zh.ReaderEnhanceOff())
	scrollInto(h, enhance)
	pickMenu(h, enhance, zh.ReaderEnhanceAuto())
	if savedConfig(h).readerEnhance() != enhanceAuto {
		t.Fatal("Automatic enhancement should be available with only Waifu2x installed")
	}
	install(span)
	if h.tt.HasText(zh.SettingsUpscaleModelHint()) {
		t.Fatal("Core ML should not prompt to install a third model tier")
	}
	picker := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelWaifu2xV3ArtDefault())
	scrollInto(h, picker)
	pickMenu(h, picker, zh.SettingsUpscaleModelIJaNaiV3SPAN())
	if got := savedConfig(h).upscaleModel(); got != upscale.ModelIJaNaiV3SPAN {
		t.Fatalf("Unexpected model persisted after switching to SPAN: %q", got)
	}
	spanPicker := zh.SettingsPickerAria(zh.SettingsUpscaleModel(), zh.SettingsUpscaleModelIJaNaiV3SPAN())
	pickMenu(h, spanPicker, zh.SettingsUpscaleModelWaifu2xV3ArtDefault())
	if got := savedConfig(h).UpscaleModel; got != "" {
		t.Fatalf("Switching back to Waifu2x should restore the default value, got %q", got)
	}
	act(func() { h.a.uninstallEngine(waifu.ID) })()
	h.until("Waifu2x uninstalled", func() bool { return !h.a.upscaleInstalled()[waifu.ID] })
	if !h.a.upscaleInstalled()[span.ID] || h.tt.HasText(zh.SettingsUpscaleModel()) {
		t.Fatal("Removing Waifu2x should keep SPAN and hide the picker")
	}
	scrollInto(h, zh.SettingsUpscaleUninstall())
	h.click(zh.SettingsUpscaleUninstall())
	h.until("SPAN uninstalled", func() bool {
		return !h.a.upscaleInstalled()[span.ID] && h.tt.HasText(zh.SettingsUpscaleInstall(sizeText(zh, span.ArchiveBytes)))
	})
}

func TestUpscaleCoreMLReaderModel(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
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
		t.Fatalf("No models should be offered without plugins, got %d", len(opts))
	}
	onlyAddon := map[upscale.EngineID]bool{upscale.EngineAnimeSharpV4: true}
	if opts := upscaleModelOptions(zh, onlyAddon); len(opts) != 0 {
		t.Fatalf("No models should be available with only add-on models and no base engine, got %d", len(opts))
	}

	onlyBase := map[upscale.EngineID]bool{upscale.EngineDirectML: true, upscale.EngineSpan: true, upscale.EngineWaifu: true}
	baseOpts := upscaleModelOptions(zh, onlyBase)
	if len(baseOpts) != 2 ||
		baseOpts[0].value != string(upscale.ModelIJaNaiV3SPAN) ||
		baseOpts[1].value != string(upscale.ModelWaifu2xV3Art) ||
		baseOpts[1].label != zh.SettingsUpscaleModelWaifu2xV3ArtDefault() {
		t.Fatalf("Installing lightweight and balanced models should offer two tiers: %#v", baseOpts)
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
		t.Fatalf("Installing all models should offer all three tiers: %#v", allOpts)
	}
}

func TestUpscaleStripPrioritizesEveryVisiblePage(t *testing.T) {
	h := stripHarness(t, 12, 400, 100)
	r := h.a.reader
	h.until("multiple pages visible", func() bool { first, last := r.shownRange(); return last > first })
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
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("three original images", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil && r.pages[2].image != nil })
	gate := &readerGateRunner{started: make(chan string, 12), allow: make(chan struct{}, 1), output: solidImage(32, 48, color.RGBA{A: 255})}
	h.a.upscale.runner = gate
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	defer h.a.closeUpscale()
	act(func() { h.a.setEnhance(enhanceAI) })()
	h.until("three pages queued", func() bool {
		return r.pages[0].upscaleKey != "" && r.pages[1].upscaleKey != "" && r.pages[2].upscaleKey != ""
	})
	waitStart := func(i int) {
		t.Helper()
		h.until("Inference on the target page started", func() bool {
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
	h.until("Jump target page displayed first", func() bool { return r.pages[2].upscaled != nil })
	shown := r.pages[2].upscaled
	act(func() { h.a.show(1) })()
	waitStart(1)
	gate.allow <- struct{}{}
	h.until("return to paged display", func() bool { return r.pages[1].upscaled != nil })
	act(func() { h.a.show(2) })()
	if r.pages[2].upscaled != shown || r.pages[2].upscalePending {
		t.Fatal("A completed page should retain its bitmap without queuing again")
	}
}

// ioGate pauses fake disk operations until released. arrived counts entries at the gate even if it is already open.
type ioGate struct {
	mu      sync.Mutex
	ch      chan struct{}
	arrived atomic.Int32
}

func (g *ioGate) shut() {
	g.mu.Lock()
	if g.ch == nil {
		g.ch = make(chan struct{})
	}
	g.mu.Unlock()
}

func (g *ioGate) open() {
	g.mu.Lock()
	if g.ch != nil {
		close(g.ch)
		g.ch = nil
	}
	g.mu.Unlock()
}

func (g *ioGate) wait() {
	g.mu.Lock()
	ch := g.ch
	g.mu.Unlock()
	g.arrived.Add(1)
	if ch != nil {
		<-ch
	}
}

// returnsPromptly runs a UI-thread action in a separate goroutine. On timeout, release the gate before failing so teardown cannot hang.
func returnsPromptly(t *testing.T, what string, release func(), fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		release()
		<-done
		t.Fatalf("%s blocked on disk I/O on the UI thread", what)
	}
}

func TestSettingsUpscaleCacheDiskIOOffUIThread(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	scanG, clearG, trimG := &ioGate{}, &ioGate{}, &ioGate{}
	// Count first, then block at the gate. Late delivery returns the old count.
	setForTest(t, &upscaleCacheUsage, func(c *upscale.Cache) int64 { n := c.Usage(); scanG.wait(); return n })
	setForTest(t, &upscaleCacheTrim, func(root string, limit int64) { trimG.wait(); upscale.Trim(root, limit) })
	setForTest(t, &upscaleCacheClear, func(c *upscale.Cache) error { clearG.wait(); return c.Clear() })

	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
	joinCacheWorkers(t, h, scanG, clearG, trimG)
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	cache := h.a.upscaleCache()
	if err := cache.Put("entry", bytes.Repeat([]byte{7}, 4096)); err != nil {
		t.Fatal(err)
	}
	want := cache.Usage()
	settle := func(what string, cond func() bool) {
		t.Helper()
		h.until(what, func() bool { return h.a.inflight.Load() == 0 && cond() })
	}

	// On opening Settings, calculate usage in the background. Show loading until it is measured, not an unmeasured zero.
	scanG.shut()
	returnsPromptly(t, "Settings page opened", scanG.open, func() { h.openSettings(zh.SettingsTabRead()) })
	h.tt.Frame()
	if h.tt.HasText(zh.SettingsUpscaleCacheUsage()) {
		t.Fatal("The usage row appeared before usage was measured")
	}
	scanG.open()
	settle("统计出占用", func() bool { return h.tt.HasText(zh.SettingsUpscaleCacheUsage()) })
	scrollInto(h, zh.SettingsUpscaleCacheUsage())
	settle("统计出占用", func() bool { return h.a.upscale.cacheBytes == want && h.tt.HasText(sizeText(zh, want)) })

	// Clear in the background with the button disabled. An older count started before deletion must not overwrite its result.
	// Measure the pre-clear usage, hold the result until the clear and UI completion finish, then deliver it.
	clearG.shut()
	returnsPromptly(t, "cache cleared", clearG.open, func() { clickUpscaleClear(h) })
	if !h.a.upscale.cacheClearing {
		t.Fatal("Cache clearing should run in the background")
	}
	if _, ok := cache.Get("entry"); !ok {
		t.Fatal("The cache should not be deleted before the gate is released")
	}
	scanG.shut()
	counted := scanG.arrived.Load()
	returnsPromptly(t, "recompute stats", scanG.open, h.a.refreshUpscaleCacheUsage)
	h.until("Pre-clear usage measured", func() bool { return scanG.arrived.Load() > counted })
	clearG.open()
	h.until("clear completed", func() bool { return !h.a.upscale.cacheClearing })
	if _, ok := cache.Get("entry"); ok || h.a.upscale.cacheBytes != 0 {
		t.Fatalf("Cache should be empty and usage zero after clearing: %d", h.a.upscale.cacheBytes)
	}
	scanG.open()
	settle("过时的统计交回", func() bool { return true })
	if got := h.a.upscale.cacheBytes; got != 0 {
		t.Fatalf("A late pre-clear usage count overwrote the cleared result: %d", got)
	}

	// On a limit change, trim and count in the background.
	if err := cache.Put("entry", bytes.Repeat([]byte{7}, 4096)); err != nil {
		t.Fatal(err)
	}
	trimG.shut()
	returnsPromptly(t, "change the cache limit", trimG.open, func() { h.a.setUpscaleCacheLimit(64) })
	if got := savedConfig(h).UpscaleCacheLimitMB; got != 64 {
		t.Fatalf("The limit should be saved immediately: %d", got)
	}
	trimG.open()
	settle("按新上限重新统计", func() bool { return h.a.upscale.cacheBytes == want })
}

// Track a standalone usage count as well. Cleanup waits for it before removing the cache directory or restoring the stat hook.
// Otherwise opening Settings and finishing the test can leave a worker touching the removed path or restored hook.
func TestUpscaleCacheScanIsJoined(t *testing.T) {
	g := &ioGate{}
	setForTest(t, &upscaleCacheUsage, func(c *upscale.Cache) int64 { g.wait(); return c.Usage() })
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
	joinCacheWorkers(t, h, g)
	g.shut()
	h.a.refreshUpscaleCacheUsage()
	h.until("Usage scan reached the gate", func() bool { return g.arrived.Load() > 0 })
	joined := make(chan struct{})
	go func() {
		h.a.upscale.cacheScans.Wait()
		close(joined)
	}()
	select {
	case <-joined:
		g.open()
		t.Fatal("The background usage scan was not registered, so shutdown could not wait for it")
	case <-time.After(50 * time.Millisecond):
	}
	g.open()
	select {
	case <-joined:
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown was still waiting after the scan gate was released")
	}
}

// If the reader saves a new page after deletion but before UI completion, the clear callback must not overwrite invalidated usage with a presumed zero.
// Recount instead; otherwise usage can remain stuck at zero and the Clear button stay disabled.
func TestUpscaleCacheRecountsAfterClear(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	var h *harness
	late := bytes.Repeat([]byte{9}, 4096)
	setForTest(t, &upscaleCacheClear, func(c *upscale.Cache) error {
		err := c.Clear()
		// Deliver the new page's result on the UI thread before clear completion, as finishPageUpscaleResult does.
		if err := c.Put("late", late); err != nil {
			panic(err)
		}
		h.a.post(func() { h.a.upscale.cacheKnown = false })
		return err
	})
	h, cache := cacheHarness(t)
	h.openSettings(zh.SettingsTabRead())
	h.until("disk usage computed", func() bool { return h.a.inflight.Load() == 0 && h.a.upscale.cacheMeasured })
	scrollInto(h, zh.SettingsUpscaleCacheUsage())
	clickUpscaleClear(h)
	h.until("clear completed", func() bool { return h.a.inflight.Load() == 0 && !h.a.upscale.cacheClearing })
	if _, ok := cache.Get("late"); !ok {
		t.Fatal("Pages stored after the clear should remain in the cache")
	}
	h.until("Usage recounted with pages stored after clearing", func() bool {
		return h.a.inflight.Load() == 0 && h.a.upscale.cacheKnown && h.a.upscale.cacheBytes == cache.Usage()
	})
	if h.a.upscale.cacheBytes == 0 {
		t.Fatal("Usage did not include pages stored after clearing")
	}
}

// The page cache row on the same page shows the same text, so find the button by its accessible name.
func clickUpscaleClear(h *harness) {
	h.t.Helper()
	r, ok := buttonNamed(h, zh.SettingsUpscaleClearCache())
	if !ok {
		h.t.Fatalf("no button clears the upscale cache; visible text: %q", h.tt.Texts())
	}
	h.tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	h.tt.Frame()
}

// progressCount counts progress indicators in the accessibility tree.
func progressCount(h *harness) int {
	n := 0
	for _, node := range h.tt.AccessAll() {
		if node.Role == ui.RoleProgress {
			n++
		}
	}
	return n
}

// If a removed plugin has a remaining cache, show one loading row while measuring whether cache controls should appear.
// Positive usage reveals limit and usage rows. A post-clear measurement of zero hides those rows and the loading indicator.
func TestUpscaleCacheProbeWithoutEngines(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	g := &ioGate{}
	setForTest(t, &upscaleCacheUsage, func(c *upscale.Cache) int64 { g.wait(); return c.Usage() })
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
	joinCacheWorkers(t, h, g)
	if err := h.a.upscaleCache().Put("entry", bytes.Repeat([]byte{7}, 4096)); err != nil {
		t.Fatal(err)
	}
	g.shut()
	h.openSettings(zh.SettingsTabRead())
	h.until("Usage scan reached the gate", func() bool { return g.arrived.Load() > 0 })
	h.tt.Frame()
	if h.tt.HasText(zh.SettingsUpscaleCacheLimit()) || h.tt.HasText(zh.SettingsUpscaleCacheUsage()) {
		t.Fatal("Cache limit and clear controls should be hidden with no plugin installed and usage not yet measured")
	}
	if progressCount(h) == 0 {
		t.Fatal("A loading row should be shown before usage is measured")
	}
	g.open()
	h.until("Remaining cache usage measured", func() bool { return h.a.inflight.Load() == 0 && h.tt.HasText(zh.SettingsUpscaleCacheUsage()) })
	if progressCount(h) != 0 {
		t.Fatal("The measured usage should replace the loading row")
	}
	scrollInto(h, zh.SettingsUpscaleCacheUsage())
	clickUpscaleClear(h)
	h.until("Cache rows hidden after clearing", func() bool {
		return h.a.inflight.Load() == 0 && !h.a.upscale.cacheClearing && h.a.upscale.cacheKnown &&
			!h.tt.HasText(zh.SettingsUpscaleCacheLimit()) && progressCount(h) == 0
	})
}

// Register joinCacheWorkers after the temporary directory and fake hooks, so it runs before their cleanup in LIFO order.
// Unblock and join all background cache work even on failure, before restoring hooks or removing the directory.
func joinCacheWorkers(t *testing.T, h *harness, gates ...*ioGate) {
	t.Cleanup(func() {
		for _, g := range gates {
			g.open()
		}
		// Completed workers may still have UI callbacks queued. Drain those too.
		if err := h.drainWithin("Cache task cleanup", func() bool { return h.a.inflight.Load() == 0 && !h.a.cacheJobsActive() }, 5*time.Second); err != nil {
			t.Error(err)
		}
	})
}

// useCacheRoot puts the cache in dir and registers a cleanup to join the background usage count, cover workers and page loads before deleting dir.
// It also runs before restoring the earlier stat hook. None of them is in cacheJobs; only this helper and stopApp wait for them.
func (h *harness) useCacheRoot(dir string) {
	h.a.cacheRoot = dir
	h.t.Cleanup(func() {
		h.a.upscale.cacheScans.Wait()
		h.a.stop() // Cover workers run until the session ends.
		h.a.coverWork.Wait()
		h.a.pageWork.Wait()
	})
}

// cacheHarness connects to a fake server, sets a temporary cache root, and seeds one 4 KiB derived image for that server.
func cacheHarness(t *testing.T, gates ...*ioGate) (*harness, *upscale.Cache) {
	t.Helper()
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
	joinCacheWorkers(t, h, gates...)
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())
	cache := h.a.upscaleCache()
	if err := cache.Put("entry", bytes.Repeat([]byte{7}, 4096)); err != nil {
		t.Fatal(err)
	}
	return h, cache
}

// After rapid limit saves, a queued trim superseded by a newer limit must not delete anything. Apply only the latest limit.
func TestSettingsUpscaleCacheTrimsSerialize(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	g := &ioGate{}
	var mu sync.Mutex
	var trimmed []int64
	setForTest(t, &upscaleCacheTrim, func(root string, limit int64) {
		mu.Lock()
		trimmed = append(trimmed, limit)
		mu.Unlock()
		g.wait()
	})
	h, _ := cacheHarness(t, g)
	calls := func() []int64 {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(trimmed)
	}

	g.shut()
	h.a.setUpscaleCacheLimit(1)
	h.until("First trim started", func() bool { return len(calls()) == 1 })
	h.a.setUpscaleCacheLimit(2)
	h.a.setUpscaleCacheLimit(3)
	time.Sleep(50 * time.Millisecond) // Let queued trims try to run while the gate is occupied. With serialization, they can only wait for the lock.
	if got := calls(); len(got) != 1 {
		t.Fatalf("A later trim started before the previous trim finished: %v", got)
	}
	g.open()
	h.until("all pages cropped", func() bool { return h.a.inflight.Load() == 0 })
	mb := int64(1 << 20)
	if got := calls(); !slices.Equal(got, []int64{1 * mb, 3 * mb}) {
		t.Fatalf("A superseded limit was applied or the latest limit was missed: %v", got)
	}
}

// Serialize clearing and Settings trimming: trim uses the total seen during its scan, so a concurrent clear could cause it to delete too much from another server.
func TestSettingsUpscaleCacheClearWaitsTrim(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	g := &ioGate{}
	var cleared atomic.Int32
	setForTest(t, &upscaleCacheTrim, func(root string, limit int64) { g.wait() })
	setForTest(t, &upscaleCacheClear, func(c *upscale.Cache) error { cleared.Add(1); return c.Clear() })
	h, cache := cacheHarness(t, g)

	g.shut()
	h.a.setUpscaleCacheLimit(1)
	h.until("crop started", func() bool { return g.arrived.Load() == 1 })
	h.a.clearUpscaleCache()
	time.Sleep(50 * time.Millisecond) // Let clear try to start before trim completes. With serialization, clear can only wait for the lock.
	if cleared.Load() != 0 {
		t.Fatal("Cache clear started before the trim finished")
	}
	g.open()
	h.until("clear completed", func() bool { return h.a.inflight.Load() == 0 && !h.a.upscale.cacheClearing })
	if _, ok := cache.Get("entry"); ok || cleared.Load() != 1 {
		t.Fatalf("Cache clear did not follow the trim: %d clears", cleared.Load())
	}
}

// Trimming scans all servers. If the session switches mid-trim, invalidate any usage the new session counted before the trim and count again.
// Do not apply the old session's count to the new one.
func TestSettingsUpscaleCacheTrimOutlivesSession(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	g := &ioGate{}
	setForTest(t, &upscaleCacheTrim, func(root string, limit int64) { g.wait(); upscale.Trim(root, 1) })
	h, cache := cacheHarness(t, g)
	want := cache.Usage()

	g.shut()
	h.a.setUpscaleCacheLimit(1)
	h.until("crop started", func() bool { return g.arrived.Load() == 1 })
	h.a.resetSession()
	next := h.a.upscaleCache()
	if next == nil || next == cache {
		t.Fatal("The cache should reopen after switching sessions")
	}
	h.a.refreshUpscaleCacheUsage()
	h.until("New session measured usage before trimming", func() bool { return h.a.upscale.cacheMeasured })
	if got := h.a.upscale.cacheBytes; got != want {
		t.Fatalf("New-session pre-trim usage = %d, want %d", got, want)
	}
	g.open()
	h.until("crop completed", func() bool { return h.a.inflight.Load() == 0 && !h.a.cacheJobsActive() })
	if h.a.upscale.cacheKnown {
		t.Fatalf("After trimming, the new session still uses the pre-trim usage %d without recounting", h.a.upscale.cacheBytes)
	}
	h.a.refreshUpscaleCacheUsage()
	h.until("recompute stats", func() bool { return h.a.inflight.Load() == 0 })
	if got := h.a.upscale.cacheBytes; got != 0 {
		t.Fatalf("Unexpected usage after the post-trim recount: %d", got)
	}
}

// If the user signs out during clear and signs back into the same server, the new session shares the cache directory. Invalidate and recount any pre-clear usage.
// Do not apply the old session's clear result to the new session.
func TestSettingsUpscaleCacheClearOutlivesSameServerLogin(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	g := &ioGate{}
	setForTest(t, &upscaleCacheClear, func(c *upscale.Cache) error { g.wait(); return c.Clear() })
	h, cache := cacheHarness(t, g)
	want := cache.Usage()

	g.shut()
	h.a.clearUpscaleCache()
	h.until("clear started", func() bool { return g.arrived.Load() == 1 })
	h.a.resetSession()
	next := h.a.upscaleCache()
	if next == nil || next == cache {
		t.Fatal("The cache should reopen after switching sessions")
	}
	h.a.refreshUpscaleCacheUsage()
	h.until("New session measured usage before clearing", func() bool { return h.a.upscale.cacheMeasured })
	if got := h.a.upscale.cacheBytes; got != want {
		t.Fatalf("New-session pre-clear usage = %d, want %d", got, want)
	}
	g.open()
	h.until("clear completed", func() bool { return h.a.inflight.Load() == 0 && !h.a.cacheJobsActive() })
	if h.a.upscale.cacheKnown {
		t.Fatalf("After clearing, the new session still uses the pre-clear usage %d without recounting", h.a.upscale.cacheBytes)
	}
	h.a.refreshUpscaleCacheUsage()
	h.until("recompute stats", func() bool { return h.a.inflight.Load() == 0 })
	if got := h.a.upscale.cacheBytes; got != 0 {
		t.Fatalf("Unexpected usage after the post-clear recount: %d", got)
	}
}

// Saving a page and returning to Settings can start a count while trimming is in flight, before the files are removed.
// After trimming, use a post-trim measurement rather than that count.
func TestSettingsUpscaleCacheTrimSupersedesEarlierScan(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	g := &ioGate{}
	setForTest(t, &upscaleCacheTrim, func(root string, limit int64) { g.wait(); upscale.Trim(root, 1) })
	h, cache := cacheHarness(t, g)
	want := cache.Usage()

	g.shut()
	h.a.setUpscaleCacheLimit(1)
	h.until("crop started", func() bool { return g.arrived.Load() == 1 })
	h.a.upscale.cacheKnown = false // Save a page through finishPageUpscaleResult and return to Settings.
	h.a.refreshUpscaleCacheUsage()
	h.until("Usage measured before trimming", func() bool { return h.a.upscale.cacheMeasured && h.a.upscale.cacheBytes == want })
	g.open()
	h.until("crop completed", func() bool { return h.a.inflight.Load() == 0 && !h.a.cacheJobsActive() })
	if u := &h.a.upscale; u.cacheKnown && u.cacheBytes != 0 {
		t.Fatalf("Usage after trimming still reports the pre-trim count %d", u.cacheBytes)
	}
}

// If the user quits during a background clear, hide the window and keep disk waits off the UI thread. Even after the shutdown deadline, exit only when the clear completes.
func TestQuitWaitsUpscaleCacheClearOffUIThread(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	setForTest(t, &quitWait, 20*time.Millisecond)
	g := &ioGate{}
	setForTest(t, &upscaleCacheClear, func(c *upscale.Cache) error { g.wait(); return c.Clear() })
	h, cache := cacheHarness(t, g)
	f := &fakeShell{}
	f.install(h.a)

	g.shut()
	h.a.clearUpscaleCache()
	h.until("clear started", func() bool { return g.arrived.Load() == 1 })
	var ready bool
	returnsPromptly(t, "exit", g.open, func() { ready = h.a.readyToQuit() })
	if ready {
		t.Fatal("Quit before clearing the cache finished")
	}
	if f.hidden != 1 || f.quits != 0 {
		t.Fatalf("window hidden %d times, app quit %d times", f.hidden, f.quits)
	}
	time.Sleep(5 * quitWait) // The shutdown wait has expired and its timeout callback is queued on the UI thread.
	returnsPromptly(t, "quit cleanup after wait expires", g.open, func() { h.drain("Quit wait deadline", func() bool { return true }) })
	if f.quits != 0 {
		t.Fatal("The quit deadline abandoned a cache clear already in progress")
	}
	if _, ok := cache.Get("entry"); !ok {
		t.Fatal("The cache should not be deleted before the gate is released")
	}
	g.open()
	h.until("Quit after cache clear completed", func() bool { return f.quits == 1 })
	if _, ok := cache.Get("entry"); ok {
		t.Fatal("Cache clear did not finish before quitting")
	}
}

// slowStopRunner imitates slow teardown: inference ignores cancellation, and Close and StopEngine both wait for release.
// This models the seconds a real subprocess can spend in cancel grace periods and shutdown waits.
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

// promptly runs the UI-thread call in a separate goroutine. Release the fake runner before failing a timeout so teardown does not hang.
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
		t.Fatalf("%s blocked the UI thread waiting for the runner to finish", what)
	}
}

func TestUpscaleSessionSwitchClosesRunnerInBackground(t *testing.T) {
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })

	runner := &slowStopRunner{release: make(chan struct{}), started: make(chan struct{}, 1)}
	h.a.upscale.runner = runner
	var delivered atomic.Int32
	h.a.upscaleScheduler().Submit(upscale.Job{Key: "k", Generation: h.a.upscale.gen, Data: []byte("x"), Model: upscale.ModelWaifu2xV3Art,
		OnDone: func(image.Image, error) { delivered.Add(1) }})
	<-runner.started

	promptly(t, "switch sessions", runner.release, h.a.resetSession)
	if h.a.upscale.sched != nil || len(h.a.upscale.retiring) != 1 {
		t.Fatalf("The old scheduler should detach and close in the background: sched=%v retiring=%d", h.a.upscale.sched, len(h.a.upscale.retiring))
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
		t.Fatal("Background shutdown did not finish")
	}
	if !runner.closed.Load() {
		t.Fatal("The runner did not close")
	}
	if n := delivered.Load(); n != 0 {
		t.Fatalf("The closed session should receive no result callbacks: %d callbacks", n)
	}
}

func TestUpscaleUninstallStopsWorkerInBackground(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	runner := &slowStopRunner{release: make(chan struct{}), started: make(chan struct{}, 1)}
	h.a.upscale.runner = runner
	h.a.upscaleScheduler()
	// Switch sessions once to leave a runner closing in the background. Uninstall waits for it to release the plugin files.
	promptly(t, "switch sessions", runner.release, h.a.resetSession)

	promptly(t, "uninstall extension", runner.release, func() { h.a.uninstallEngine(upscale.EngineSpan) })
	if !h.a.upscale.removing[upscale.EngineSpan] || !h.a.upscaleInstalled()[upscale.EngineSpan] {
		t.Fatal("Uninstall should run in the background and show the uninstalling state until done")
	}
	h.a.startEngineInstall(upscale.EngineAnimeSharpV4)
	if len(h.a.upscale.installing) != 0 {
		t.Fatal("An install started while uninstalling")
	}

	close(runner.release)
	h.until("uninstall completed", func() bool {
		return !h.a.upscale.removing[upscale.EngineSpan] && !h.a.upscaleInstalled()[upscale.EngineSpan]
	})
	if got := runner.marks(); !slices.Equal(got, []string{"close", "stop"}) {
		t.Fatalf("The old runner should close before stopping the child process and deleting files: %v", got)
	}
}

// Exit must join background uninstall rather than abandoning plugin deletion midway.
func TestUpscaleQuitWaitsForBackgroundUninstall(t *testing.T) {
	setForTest(t, &upscaleSupported, true)
	h := newHarness(t, "NONE", nil, "")
	h.connect()
	h.until("library", func() bool { return h.tt.HasText("虚构作品 1") })
	h.useCacheRoot(t.TempDir())
	installFakeEngines(t, h.a, h.a.upscalePluginRoot())

	runner := &slowStopRunner{release: make(chan struct{}), started: make(chan struct{}, 1)}
	h.a.upscale.runner = runner
	h.a.upscaleScheduler()
	promptly(t, "switch sessions", runner.release, h.a.resetSession)
	promptly(t, "uninstall extension", runner.release, func() { h.a.uninstallEngine(upscale.EngineSpan) })

	quit := make(chan struct{})
	go func() {
		defer close(quit)
		h.a.closeUpscale()
	}()
	select {
	case <-quit:
		t.Fatal("Quit stopped waiting before uninstall finished")
	case <-time.After(100 * time.Millisecond):
	}
	close(runner.release)
	select {
	case <-quit:
	case <-time.After(5 * time.Second):
		t.Fatal("Quit kept waiting after uninstall finished")
	}
	if _, ok := h.a.upscaleManager().Installed(upscale.EngineSpan); ok {
		t.Fatal("The plugin should be removed before quitting")
	}
}

// Do not schedule inference while uninstall is in flight; a newly started runner could hold the files being deleted.
func TestUpscaleReaderStopsSchedulingDuringUninstall(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("three original images", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil && r.pages[2].image != nil })
	h.a.upscale.runner = &stubUpscaleRunner{out: solidImage(32, 48, color.RGBA{A: 255})}
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	defer h.a.closeUpscale()
	h.a.upscale.removing = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	act(func() { h.a.setEnhance(enhanceAI) })()
	// Wait until page 1 has either entered inference or been classified as not needing AI.
	h.until("Routing chosen for page 1", func() bool { return r.pages[0].upscaleKey != "" || r.pages[0].upscaleDone })
	h.settle()
	for i := range r.pages {
		if r.pages[i].upscaleKey != "" {
			t.Fatalf("Inference was still dispatched for page %d during uninstall", i)
		}
	}
	if h.a.upscale.sched != nil {
		t.Fatal("No scheduler should be created while uninstalling")
	}
	act(func() {
		delete(h.a.upscale.removing, upscale.EngineCoreMLWaifu)
		h.a.syncReaderUpscale()
	})()
	h.until("Scheduling resumes after uninstall", func() bool { return r.pages[0].upscaleKey != "" })
}

// Upscale output is independent of cropping and filters. A mid-inference appearance change lets the work finish and applies the new look afterward, without cancellation or reinference.
func TestUpscaleLookChangeKeepsInFlightInference(t *testing.T) {
	h := readerHarness(t, "ltr", 2, zh.DetailChapterRowProgress("第 1 话", zh.DetailRead()))
	r := h.a.reader
	h.until("three original images", func() bool { return r.pages[0].image != nil && r.pages[1].image != nil && r.pages[2].image != nil })
	gate := &readerGateRunner{started: make(chan string, 12), allow: make(chan struct{}, 4), output: solidImage(32, 48, color.RGBA{R: 200, G: 40, B: 40, A: 255})}
	h.a.upscale.runner = gate
	h.a.upscale.installed = map[upscale.EngineID]bool{upscale.EngineCoreMLWaifu: true}
	defer h.a.closeUpscale()
	act(func() { h.a.setEnhance(enhanceAI) })()
	h.until("First page inference started", func() bool {
		return r.pages[0].upscaleKey != "" && len(gate.started) > 0 && <-gate.started == r.pages[0].upscaleKey
	})
	key := r.pages[0].upscaleKey
	act(func() { h.a.setFilters(100, 0, true, false) })()
	if !r.look.gray {
		t.Fatal("Grayscale should already be active")
	}
	gate.allow <- struct{}{}
	h.until("First upscaled page displayed with new settings", func() bool {
		p := r.pages[0]
		return p.upscaled != nil && p.upscaleLook == r.look
	})
	if w, h := r.pages[0].upscaled.Size(); w != 32 || h != 48 || !r.pages[0].upscaleLook.gray {
		t.Fatalf("The displayed upscaled image should use the inference result with the new grayscale setting: %dx%d %+v", w, h, r.pages[0].upscaleLook)
	}
	for len(gate.started) > 0 {
		if id := <-gate.started; id == key {
			t.Fatal("Changing appearance should not cancel and restart in-flight inference")
		}
	}
}

func TestReaderEnhanceHintCopy(t *testing.T) {
	a := &app{}
	prev := upscaleSupported
	defer func() { upscaleSupported = prev }()

	upscaleSupported = false
	if got := a.readerEnhanceHint(zh); got != "" {
		t.Errorf("The hint should be absent when upscaling is unsupported: %q", got)
	}
	upscaleSupported = true
	if got := a.readerEnhanceHint(zh); got != "" {
		t.Errorf("The hint should not point to downloads without a model catalog: %q", got)
	}
	a.cacheRoot = t.TempDir()
	a.upscale.installed = map[upscale.EngineID]bool{}
	if got := a.readerEnhanceHint(zh); got != zh.SettingsReaderEnhanceHintInstall() {
		t.Errorf("With installable models but none installed, the hint should point to downloads: %q", got)
	}
	a.upscale.installed[upscale.EngineCoreML] = true
	if got := a.readerEnhanceHint(zh); got != "" {
		t.Errorf("The hint should not be repeated when a model is installed: %q", got)
	}
}

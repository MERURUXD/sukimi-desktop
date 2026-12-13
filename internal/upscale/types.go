// Package upscale 管理 Sukimi Desktop 的可选 AI 超分引擎、分辨率自动路由、
// 服务端隔离派生缓存，以及面向上屏优先级的任务调度。
package upscale

import "runtime"

// EngineID 标识一个可按需下载安装的外部超分组件（运行时引擎或模型包）。
type EngineID string

const (
	EngineDirectML     EngineID = "directml-runtime"
	EngineSpan         EngineID = "directml-span"
	EngineWaifu        EngineID = "directml-waifu"
	EngineCoreML       EngineID = "coreml-span"
	EngineCoreMLWaifu  EngineID = "coreml-waifu"
	EngineAnimeSharpV4 EngineID = "animesharp-v4"
)

// ModelID 标识预设的超分模型及其固定推理参数。
type ModelID string

const (
	// ModelIJaNaiV3SPAN 为轻量档（IllustrationJaNai V3detail SPAN 2x，核显友好）。
	ModelIJaNaiV3SPAN ModelID = "ijanai-v3detail-span"
	// ModelWaifu2xV3Art 为均衡默认档（Waifu2x V3 Art 2x Noise 1，黑白与彩色通用）。
	ModelWaifu2xV3Art ModelID = "waifu2x-v3-art"
	// ModelAnimeSharpV4 为极高画质按需下载档（2x-AnimeSharpV4 Fast RCAN-PU）。
	ModelAnimeSharpV4 ModelID = "animesharp-v4-rcan"
)

// 安全与资源上限常量。
const (
	MaxInputSide      = 2500
	MaxInputPixels    = 4_000_000
	MaxArchiveBytes   = 128 << 20
	MaxExtractedBytes = 256 << 20
	MaxExtractedFiles = 512
	DefaultCacheLimit = int64(1) << 30
)

// EngineSpec 描述官方或上游超分组件的来源、校验信息与必需结构。
type EngineSpec struct {
	ID           EngineID
	Name         string
	Version      string
	URL          string
	SHA256       string
	ArchiveBytes int64
	// SingleFile 是单个模型文件的安装路径。zipModel 非空时只取 ZIP 内该模型的 DEFLATE 数据。
	SingleFile string
	zipModel   *zipModelRange
	// RequiresEngine 非空时表示运行该模型包需要同时安装对应的底层运行时引擎。
	RequiresEngine EngineID
	Executable     string
	RequiredFiles  []string
	RequiredDirs   []string
}

// ModelSpec 描述单个超分模型所属组件、ONNX 文件路径与分块拼接几何参数。
type ModelSpec struct {
	ID            ModelID
	Engine        EngineID
	RuntimeEngine EngineID
	ModelFile     string
	Scale         int
	TileSize      int
	ModelOutCrop  int
	InPad         int
	OutBlend      int
	// CacheRev 在该模型已缓存的输出有误时递增，换掉缓存键让旧结果失效；0 不参与键的计算。
	CacheRev byte
}

const windowsAssets = "https://github.com/MERURUXD/sukimi-desktop/releases/download/upscale-models-v3/"

var defaultEngines = []EngineSpec{
	{
		ID:            EngineDirectML,
		Name:          "DirectML",
		Version:       "1.24.4-1.15.4",
		URL:           windowsAssets + "directml-runtime-x64.zip",
		SHA256:        "05211322e375570b9f28142e71053857c1f5ac16383205ed8855a5ead1c96d9c",
		ArchiveBytes:  15_571_047,
		RequiredFiles: []string{"onnxruntime.dll", "DirectML.dll", "onnxruntime_providers_shared.dll"},
	},
	{
		ID:             EngineSpan,
		Name:           "IllustrationJaNai SPAN",
		Version:        "3.0.0-op17",
		URL:            windowsAssets + "directml-span.zip",
		SHA256:         "913db8b411fdf637e476fea85ed2c0f68ddf52ffd0c3f232dcf69ca339424e4c",
		ArchiveBytes:   775_792,
		RequiresEngine: EngineDirectML,
		RequiredFiles:  []string{spanFile},
	},
	{
		ID:             EngineWaifu,
		Name:           "Waifu2x V3 Art",
		Version:        "3.0.0-fp16",
		URL:            windowsAssets + "directml-waifu.zip",
		SHA256:         "f2f07c8ef458be294119b5e22ad8ffcc261f95b64607d539385381e064108556",
		ArchiveBytes:   6_831_798,
		RequiresEngine: EngineDirectML,
		RequiredFiles:  []string{"models/noise1_scale2x.onnx"},
	},
	{
		ID:             EngineAnimeSharpV4,
		Name:           "animesharp-v4-fast-rcan-pu",
		Version:        "20250107-op17",
		URL:            "https://github.com/Kim2091/Kim2091-Models/releases/download/2x-AnimeSharpV4/2x-AnimeSharpV4_Fast_RCAN_PU_fp16_opset17.onnx",
		SHA256:         "cfdf4a3e1200d7c13669fa4df301e7ce06bdb2a3cdbb4bda5858cd4bbe995056",
		ArchiveBytes:   31_585_593,
		SingleFile:     "models/animesharp_v4_fast_rcan_pu_2x.onnx",
		RequiresEngine: EngineDirectML,
		RequiredFiles:  []string{"models/animesharp_v4_fast_rcan_pu_2x.onnx"},
		RequiredDirs:   []string{"models"},
	},
}

type zipModelRange struct {
	offset    int64
	assetSize int64
}

const (
	waifuFile            = "models/waifu2x-v3-art.onnx"
	coreMLRuntimeVersion = "1.24.4"
	coreMLModelFormat    = "MLProgram"
	coreMLComputeUnits   = "CPUAndNeuralEngine"
	coreMLTile           = 256
	coreMLScale          = 2
	spanFile             = "models/ijanai_v3detail_span_2x.onnx"
)

var coreMLEngine = EngineSpec{
	ID:      EngineCoreML,
	Name:    "illustrationjanai-v3detail-span-coreml",
	Version: "3.0.0",
	URL:     "https://github.com/the-database/MangaJaNai/releases/download/3.0.0/IllustrationJaNai_V3detail_onnx.zip?download=1",
	// Pin the compressed SPAN member so the other models in this release asset need not be downloaded.
	SHA256:        "04d5bbd656b3deb96f22e34b2474e1151d6ad3d87b705e21a76b7102b1919522",
	ArchiveBytes:  775_895,
	SingleFile:    spanFile,
	zipModel:      &zipModelRange{offset: 7_157_152, assetSize: 139_136_442},
	RequiredFiles: []string{spanFile},
}

var coreMLWaifuEngine = EngineSpec{
	ID:            EngineCoreMLWaifu,
	Name:          "waifu2x-v3-art-noise1-scale2x-coreml",
	Version:       "3.0.0",
	URL:           "https://github.com/Kaido-MSVC/AnimeRestoreX/releases/download/models-v3-nunif-0d3d92c/waifu2x-swin_unet_v3-art-onnx-nunif-0d3d92c.zip?download=1",
	SHA256:        "428b680728586fb83ac00248aec1e76c104ef3c9e51ee4d83c3aa06d60a0de7e",
	ArchiveBytes:  13_573_460,
	SingleFile:    waifuFile,
	zipModel:      &zipModelRange{offset: 62_468_723, assetSize: 116_767_814},
	RequiredFiles: []string{waifuFile},
}

func platformEngines() []EngineSpec {
	switch {
	case runtime.GOOS == "darwin" && runtime.GOARCH == "arm64":
		if Supported {
			return []EngineSpec{coreMLEngine, coreMLWaifuEngine}
		}
		return nil
	case runtime.GOOS == "windows" && Supported:
		return defaultEngines
	default:
		return nil
	}
}

var defaultModels = []ModelSpec{
	{
		ID:            ModelIJaNaiV3SPAN,
		Engine:        EngineSpan,
		RuntimeEngine: EngineDirectML,
		ModelFile:     spanFile,
		Scale:         2,
		TileSize:      256,
		ModelOutCrop:  0,
		InPad:         16,
		OutBlend:      16,
	},
	{
		ID:            ModelWaifu2xV3Art,
		Engine:        EngineWaifu,
		RuntimeEngine: EngineDirectML,
		ModelFile:     "models/noise1_scale2x.onnx",
		Scale:         2,
		TileSize:      256,
		ModelOutCrop:  16,
		InPad:         8,
		OutBlend:      8,
	},
	{
		ID:            ModelAnimeSharpV4,
		Engine:        EngineAnimeSharpV4,
		RuntimeEngine: EngineDirectML,
		ModelFile:     "models/animesharp_v4_fast_rcan_pu_2x.onnx",
		Scale:         2,
		TileSize:      256,
		ModelOutCrop:  0,
		InPad:         16,
		OutBlend:      16,
	},
}

// Engines 返回支持的超分组件清单副本。
func Engines() []EngineSpec {
	specs := platformEngines()
	out := make([]EngineSpec, len(specs))
	copy(out, specs)
	return out
}

// LookupEngine 按 ID 查找组件规格。
func LookupEngine(id EngineID) (EngineSpec, bool) {
	for _, e := range platformEngines() {
		if e.ID == id {
			return e, true
		}
	}
	return EngineSpec{}, false
}

// Models 返回支持的预设模型清单副本（按轻量、均衡默认、极高画质顺序）。
func Models() []ModelSpec {
	out := make([]ModelSpec, len(defaultModels))
	copy(out, defaultModels)
	return out
}

// LookupModel 按 ID 查找模型规格。
func LookupModel(id ModelID) (ModelSpec, bool) {
	for _, m := range defaultModels {
		if m.ID == id {
			return m, true
		}
	}
	return ModelSpec{}, false
}

// ModelAvailable 判断指定模型及其依赖的推理运行时是否均已安装就绪。
func ModelAvailable(id ModelID, installed map[EngineID]bool) bool {
	spec, ok := modelForBackend(id, installed[EngineCoreML] || installed[EngineCoreMLWaifu])
	if !ok {
		return false
	}
	if !installed[spec.Engine] {
		return false
	}
	if spec.RuntimeEngine != "" && !installed[spec.RuntimeEngine] {
		return false
	}
	return true
}

// HasInstalled 判断是否至少有一个可实际执行的 AI 超分模型已就绪。
func HasInstalled(installed map[EngineID]bool) bool {
	for _, m := range defaultModels {
		if ModelAvailable(m.ID, installed) {
			return true
		}
	}
	return false
}

func modelForBackend(id ModelID, coreML bool) (ModelSpec, bool) {
	spec, ok := LookupModel(id)
	if !coreML {
		return spec, ok
	}
	switch id {
	case ModelIJaNaiV3SPAN:
		spec.Engine = EngineCoreML
	case ModelWaifu2xV3Art:
		spec.Engine = EngineCoreMLWaifu
		spec.ModelFile = waifuFile
	default:
		return ModelSpec{}, false
	}
	spec.RuntimeEngine = spec.Engine
	return spec, true
}

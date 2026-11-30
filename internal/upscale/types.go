// Package upscale 管理 Sukimi Desktop 的可选轻量 AI 超分引擎、单页内容自动路由、
// 服务端隔离派生缓存，以及面向上屏优先级的任务调度。
package upscale

// EngineID 标识一个可按需下载安装的外部超分推理引擎。
type EngineID string

const (
	EngineWaifu2xV3 EngineID = "waifu2x-v3"
	EngineWaifu2x   EngineID = "waifu2x"
	EngineRealCUGAN EngineID = "realcugan"
)

// ModelID 标识预设的超分模型及其固定推理参数。
type ModelID string

const (
	ModelWaifu2xV3Art          ModelID = "waifu2x-v3-art"
	ModelWaifu2xCunet          ModelID = "waifu2x-cunet"
	ModelRealCUGANConservative ModelID = "realcugan-se-conservative"
	ModelRealCUGANDenoise2x    ModelID = "realcugan-se-denoise2x"
	ModelRealCUGANPro          ModelID = "realcugan-pro-conservative"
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

// EngineSpec 描述官方便携引擎压缩包的来源、校验信息与必需结构。
type EngineSpec struct {
	ID            EngineID
	Name          string
	Version       string
	URL           string
	SHA256        string
	ArchiveBytes  int64
	Executable    string
	RequiredFiles []string
	RequiredDirs  []string
}

// ModelSpec 描述单个超分模型与所属引擎及命令行参数。
type ModelSpec struct {
	ID       ModelID
	Engine   EngineID
	Scale    int
	Noise    int
	ModelDir string
	// CacheRev 在该模型已缓存的输出有误时递增，换掉缓存键让旧结果失效；0 不参与键的计算。
	CacheRev byte
}

var defaultEngines = []EngineSpec{
	{
		ID:           EngineWaifu2xV3,
		Name:         "waifu2x-v3-directml",
		Version:      "20260816-ort1.24.4",
		URL:          "https://github.com/MERURUXD/sukimi-desktop/releases/download/upscale-models-v1/waifu2x-v3-directml-windows-x64.zip",
		SHA256:       "74b34fe61f4b2680505c4ed83440a1bfe436e6e4af15ecf69d79ed0d6f67515e",
		ArchiveBytes: 22_632_513,
		RequiredFiles: []string{
			"onnxruntime.dll",
			"DirectML.dll",
			"onnxruntime_providers_shared.dll",
			"models/noise1_scale2x.onnx",
		},
		RequiredDirs: []string{"models"},
	},
	{
		ID:           EngineWaifu2x,
		Name:         "waifu2x-ncnn-vulkan",
		Version:      "20250915",
		URL:          "https://github.com/nihui/waifu2x-ncnn-vulkan/releases/download/20250915/waifu2x-ncnn-vulkan-20250915-windows.zip",
		SHA256:       "7425be94b94e4c8f37a1e433ac0e0100c43790e2c37418f4b65d8235adfbdc87",
		ArchiveBytes: 35_497_352,
		Executable:   "waifu2x-ncnn-vulkan.exe",
		RequiredDirs: []string{"models-cunet"},
	},
	{
		ID:           EngineRealCUGAN,
		Name:         "realcugan-ncnn-vulkan",
		Version:      "20220728",
		URL:          "https://github.com/nihui/realcugan-ncnn-vulkan/releases/download/20220728/realcugan-ncnn-vulkan-20220728-windows.zip",
		SHA256:       "c6e08d46c11704b1e3a1ada9ddd591cb5005f52f132136c8633ba25def400e01",
		ArchiveBytes: 45_977_449,
		Executable:   "realcugan-ncnn-vulkan.exe",
		RequiredDirs: []string{"models-se", "models-pro"},
	},
}

var defaultModels = []ModelSpec{
	{
		ID:       ModelWaifu2xV3Art,
		Engine:   EngineWaifu2xV3,
		Scale:    2,
		Noise:    1,
		ModelDir: "models",
	},
	{
		ID:       ModelWaifu2xCunet,
		Engine:   EngineWaifu2x,
		Scale:    2,
		Noise:    1,
		ModelDir: "models-cunet",
		CacheRev: 1, // 四通道输入在 NVIDIA 上输出错乱分块，改为先去掉透明通道
	},
	{
		ID:       ModelRealCUGANConservative,
		Engine:   EngineRealCUGAN,
		Scale:    2,
		Noise:    -1,
		ModelDir: "models-se",
	},
	{
		ID:       ModelRealCUGANDenoise2x,
		Engine:   EngineRealCUGAN,
		Scale:    2,
		Noise:    2,
		ModelDir: "models-se",
	},
	{
		ID:       ModelRealCUGANPro,
		Engine:   EngineRealCUGAN,
		Scale:    2,
		Noise:    -1,
		ModelDir: "models-pro",
	},
}

// Engines 返回支持的推理引擎清单副本。
func Engines() []EngineSpec {
	out := make([]EngineSpec, len(defaultEngines))
	copy(out, defaultEngines)
	return out
}

// LookupEngine 按 ID 查找引擎规格。
func LookupEngine(id EngineID) (EngineSpec, bool) {
	for _, e := range defaultEngines {
		if e.ID == id {
			return e, true
		}
	}
	return EngineSpec{}, false
}

// Models 返回支持的预设模型清单副本。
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

// HasInstalled 判断是否至少有一个受支持的 AI 超分引擎已就绪。
func HasInstalled(installed map[EngineID]bool) bool {
	for _, ok := range installed {
		if ok {
			return true
		}
	}
	return false
}

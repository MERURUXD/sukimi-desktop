//go:build windows

package upscale

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	ortAPIVersion = 24

	ortLogError       = 3
	ortSequential     = 0
	ortEnableAll      = 99
	ortElemFloat      = 1
	ortArenaAllocator = 1
	ortMemTypeDefault = 0

	dmlPrefHighPerf = 1
	dmlFilterGPU    = 1

	loadWithAlteredSearchPath = 0x00000008
)

// 以下虚表槽位严格对应官方 Microsoft.ML.OnnxRuntime.DirectML 1.24.4 (ORT_API_VERSION = 24) 的 onnxruntime_c_api.h。
const (
	ortSlotGetErrorMessage                = 2
	ortSlotCreateEnv                      = 3
	ortSlotCreateSession                  = 7
	ortSlotRun                            = 9
	ortSlotCreateSessionOptions           = 10
	ortSlotSetSessionExecutionMode        = 13
	ortSlotDisableMemPattern              = 17
	ortSlotSetSessionGraphOptLevel        = 23
	ortSlotCreateTensorWithDataAsOrtValue = 49
	ortSlotGetTensorMutableData           = 51
	ortSlotCreateCpuMemoryInfo            = 69
	ortSlotReleaseEnv                     = 92
	ortSlotReleaseStatus                  = 93
	ortSlotReleaseMemoryInfo              = 94
	ortSlotReleaseSession                 = 95
	ortSlotReleaseValue                   = 96
	ortSlotReleaseSessionOptions          = 100
	ortSlotGetExecutionProviderApi        = 195

	dmlSlotAppendEP  = 0
	dmlSlotAppendEP2 = 5
)

type ortDmlDeviceOptions struct {
	Preference int32
	Filter     uint32
}

type ortTileSession struct {
	dmlMod  syscall.Handle
	ortMod  syscall.Handle
	api     *[405]uintptr
	env     uintptr
	opts    uintptr
	sess    uintptr
	memInfo uintptr
}

var (
	ortKernel32       = syscall.NewLazyDLL("kernel32.dll")
	procLoadLibraryEx = ortKernel32.NewProc("LoadLibraryExW")
	procFreeLibrary   = ortKernel32.NewProc("FreeLibrary")

	ortInputNameX  = cStringBytes("x")
	ortOutputNameY = cStringBytes("y")
)

func loadPluginDLL(path string) (syscall.Handle, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	h, _, e := procLoadLibraryEx.Call(uintptr(unsafe.Pointer(p)), 0, loadWithAlteredSearchPath)
	if h == 0 {
		return 0, fmt.Errorf("upscale: load %s failed: %w", filepath.Base(path), e)
	}
	return syscall.Handle(h), nil
}

func cStringBytes(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// nativePtr 将 C/DLL 返回的非 Go 堆静态或本地内存地址转为 unsafe.Pointer；
// 仅用于 onnxruntime.dll 拥有的只读结构体、错误串和张量缓冲区，避免触发 go vet 的 unsafeptr 误报。
func nativePtr(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func cStringGo(p uintptr) string {
	if p == 0 {
		return ""
	}
	base := nativePtr(p)
	var out []byte
	for i := uintptr(0); i < 4096; i++ {
		c := *(*byte)(unsafe.Add(base, i))
		if c == 0 {
			break
		}
		out = append(out, c)
	}
	return string(out)
}

func (s *ortTileSession) check(status uintptr, op string) error {
	if status == 0 {
		return nil
	}
	msgPtr, _, _ := syscall.SyscallN(s.api[ortSlotGetErrorMessage], status)
	msg := cStringGo(msgPtr)
	syscall.SyscallN(s.api[ortSlotReleaseStatus], status)
	return fmt.Errorf("upscale: ort %s: %s", op, msg)
}

// openORTTileSession 从插件目录动态加载配套 DirectML.dll 与 onnxruntime.dll 并创建推理会话。
// gpuID == GPUAuto 时优先选高性能 DX12 显卡；DirectML 不可用时自动退回 CPU 推理。
func openORTTileSession(pluginDir, modelPath string, gpuID int) (tileSession, error) {
	// 优先加载插件自带的 DirectML.dll，避免系统回落到 System32 里的旧版 DirectML。
	dmlH, _ := loadPluginDLL(filepath.Join(pluginDir, "DirectML.dll"))
	ortH, err := loadPluginDLL(filepath.Join(pluginDir, "onnxruntime.dll"))
	if err != nil {
		if dmlH != 0 {
			procFreeLibrary.Call(uintptr(dmlH))
		}
		return nil, err
	}

	procBase, err := syscall.GetProcAddress(ortH, "OrtGetApiBase")
	if err != nil {
		procFreeLibrary.Call(uintptr(ortH))
		if dmlH != 0 {
			procFreeLibrary.Call(uintptr(dmlH))
		}
		return nil, fmt.Errorf("upscale: OrtGetApiBase missing: %w", err)
	}
	basePtr, _, _ := syscall.SyscallN(procBase)
	if basePtr == 0 {
		procFreeLibrary.Call(uintptr(ortH))
		if dmlH != 0 {
			procFreeLibrary.Call(uintptr(dmlH))
		}
		return nil, fmt.Errorf("upscale: OrtGetApiBase returned null")
	}
	base := (*[2]uintptr)(nativePtr(basePtr))
	apiPtr, _, _ := syscall.SyscallN(base[0], ortAPIVersion)
	if apiPtr == 0 {
		procFreeLibrary.Call(uintptr(ortH))
		if dmlH != 0 {
			procFreeLibrary.Call(uintptr(dmlH))
		}
		return nil, fmt.Errorf("upscale: OrtApi version %d unavailable", ortAPIVersion)
	}

	s := &ortTileSession{
		dmlMod: dmlH,
		ortMod: ortH,
		api:    (*[405]uintptr)(nativePtr(apiPtr)),
	}
	ready := false
	defer func() {
		if !ready {
			s.Close()
		}
	}()

	logID := cStringBytes("sukimi-upscale")
	st, _, _ := syscall.SyscallN(s.api[ortSlotCreateEnv], ortLogError, uintptr(unsafe.Pointer(&logID[0])), uintptr(unsafe.Pointer(&s.env)))
	if err := s.check(st, "CreateEnv"); err != nil {
		return nil, err
	}
	st, _, _ = syscall.SyscallN(s.api[ortSlotCreateCpuMemoryInfo], ortArenaAllocator, ortMemTypeDefault, uintptr(unsafe.Pointer(&s.memInfo)))
	if err := s.check(st, "CreateCpuMemoryInfo"); err != nil {
		return nil, err
	}

	mpathW, err := syscall.UTF16PtrFromString(modelPath)
	if err != nil {
		return nil, err
	}

	if gpuID != GPUCPU {
		if err := s.initSession(mpathW, true, gpuID); err == nil {
			ready = true
			return s, nil
		}
	}
	// DirectML 不可用或强制 CPU 时，干净回退到 CPUExecutionProvider。
	if err := s.initSession(mpathW, false, GPUCPU); err != nil {
		return nil, err
	}
	ready = true
	return s, nil
}

func (s *ortTileSession) initSession(modelPathW *uint16, useDML bool, gpuID int) error {
	if s.sess != 0 {
		syscall.SyscallN(s.api[ortSlotReleaseSession], s.sess)
		s.sess = 0
	}
	if s.opts != 0 {
		syscall.SyscallN(s.api[ortSlotReleaseSessionOptions], s.opts)
		s.opts = 0
	}

	st, _, _ := syscall.SyscallN(s.api[ortSlotCreateSessionOptions], uintptr(unsafe.Pointer(&s.opts)))
	if err := s.check(st, "CreateSessionOptions"); err != nil {
		return err
	}
	st, _, _ = syscall.SyscallN(s.api[ortSlotSetSessionGraphOptLevel], s.opts, ortEnableAll)
	if err := s.check(st, "SetGraphOptLevel"); err != nil {
		return err
	}

	if useDML {
		st, _, _ = syscall.SyscallN(s.api[ortSlotDisableMemPattern], s.opts)
		if err := s.check(st, "DisableMemPattern"); err != nil {
			return err
		}
		st, _, _ = syscall.SyscallN(s.api[ortSlotSetSessionExecutionMode], s.opts, ortSequential)
		if err := s.check(st, "SetExecutionMode"); err != nil {
			return err
		}
		dmlName := cStringBytes("DML")
		var dmlAPI *[8]uintptr
		st, _, _ = syscall.SyscallN(
			s.api[ortSlotGetExecutionProviderApi],
			uintptr(unsafe.Pointer(&dmlName[0])),
			ortAPIVersion,
			uintptr(unsafe.Pointer(&dmlAPI)),
		)
		if err := s.check(st, "GetExecutionProviderApi(DML)"); err != nil {
			return err
		}
		if gpuID >= 0 {
			st, _, _ = syscall.SyscallN(dmlAPI[dmlSlotAppendEP], s.opts, uintptr(int32(gpuID)))
			if err := s.check(st, "AppendExecutionProvider_DML"); err != nil {
				return err
			}
		} else {
			devOpts := ortDmlDeviceOptions{Preference: dmlPrefHighPerf, Filter: dmlFilterGPU}
			st, _, _ = syscall.SyscallN(dmlAPI[dmlSlotAppendEP2], s.opts, uintptr(unsafe.Pointer(&devOpts)))
			if err := s.check(st, "AppendExecutionProvider_DML2"); err != nil {
				// 老版 DML 若不支持 DML2，回退到默认适配器 0。
				st, _, _ = syscall.SyscallN(dmlAPI[dmlSlotAppendEP], s.opts, 0)
				if err2 := s.check(st, "AppendExecutionProvider_DML"); err2 != nil {
					return err
				}
			}
		}
	}

	st, _, _ = syscall.SyscallN(
		s.api[ortSlotCreateSession],
		s.env,
		uintptr(unsafe.Pointer(modelPathW)),
		s.opts,
		uintptr(unsafe.Pointer(&s.sess)),
	)
	return s.check(st, "CreateSession")
}

func (s *ortTileSession) RunTile(ctx context.Context, inBuf, outBuf []float32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	shape := [4]int64{1, 3, swinV3TileSize, swinV3TileSize}
	var inVal uintptr
	st, _, _ := syscall.SyscallN(
		s.api[ortSlotCreateTensorWithDataAsOrtValue],
		s.memInfo,
		uintptr(unsafe.Pointer(&inBuf[0])),
		uintptr(len(inBuf)*4),
		uintptr(unsafe.Pointer(&shape[0])),
		4,
		ortElemFloat,
		uintptr(unsafe.Pointer(&inVal)),
	)
	if err := s.check(st, "CreateTensor"); err != nil {
		return err
	}
	defer syscall.SyscallN(s.api[ortSlotReleaseValue], inVal)

	inNames := [1]uintptr{uintptr(unsafe.Pointer(&ortInputNameX[0]))}
	outNames := [1]uintptr{uintptr(unsafe.Pointer(&ortOutputNameY[0]))}
	inputs := [1]uintptr{inVal}
	var outputs [1]uintptr

	st, _, _ = syscall.SyscallN(
		s.api[ortSlotRun],
		s.sess,
		0,
		uintptr(unsafe.Pointer(&inNames[0])),
		uintptr(unsafe.Pointer(&inputs[0])),
		1,
		uintptr(unsafe.Pointer(&outNames[0])),
		1,
		uintptr(unsafe.Pointer(&outputs[0])),
	)
	runtime.KeepAlive(inBuf)
	runtime.KeepAlive(shape)
	if err := s.check(st, "Run"); err != nil {
		return err
	}
	defer syscall.SyscallN(s.api[ortSlotReleaseValue], outputs[0])

	var outPtr *float32
	st, _, _ = syscall.SyscallN(s.api[ortSlotGetTensorMutableData], outputs[0], uintptr(unsafe.Pointer(&outPtr)))
	if err := s.check(st, "GetTensorMutableData"); err != nil {
		return err
	}
	src := unsafe.Slice(outPtr, len(outBuf))
	copy(outBuf, src)
	return nil
}

func (s *ortTileSession) Close() {
	if s.api != nil {
		if s.memInfo != 0 {
			syscall.SyscallN(s.api[ortSlotReleaseMemoryInfo], s.memInfo)
			s.memInfo = 0
		}
		if s.sess != 0 {
			syscall.SyscallN(s.api[ortSlotReleaseSession], s.sess)
			s.sess = 0
		}
		if s.opts != 0 {
			syscall.SyscallN(s.api[ortSlotReleaseSessionOptions], s.opts)
			s.opts = 0
		}
		if s.env != 0 {
			syscall.SyscallN(s.api[ortSlotReleaseEnv], s.env)
			s.env = 0
		}
	}
	if s.ortMod != 0 {
		procFreeLibrary.Call(uintptr(s.ortMod))
		s.ortMod = 0
	}
	if s.dmlMod != 0 {
		procFreeLibrary.Call(uintptr(s.dmlMod))
		s.dmlMod = 0
	}
}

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

// Supported reports whether this platform implements inference.
const Supported = runtime.GOARCH == "amd64"

const (
	ortSequential     = 0
	ortEnableAll      = 99
	ortElemFloat      = 1
	ortArenaAllocator = 1
	ortMemTypeDefault = 0

	dmlPrefHighPerf = 1
	dmlFilterGPU    = 1

	loadWithAlteredSearchPath = 0x00000008
)

const (
	dmlSlotAppendEP  = 0
	dmlSlotAppendEP2 = 5
)

type ortDmlDeviceOptions struct {
	Preference int32
	Filter     uint32
}

type ortTileSession struct {
	dmlMod        syscall.Handle
	ortMod        syscall.Handle
	api           *[407]uintptr
	env           uintptr
	opts          uintptr
	sess          uintptr
	memInfo       uintptr
	alloc         uintptr
	inNameBytes   []byte
	outNameBytes  []byte
	inElemType    int32
	outElemType   int32
	inHalfScratch []uint16
}

var (
	ortKernel32       = syscall.NewLazyDLL("kernel32.dll")
	procLoadLibraryEx = ortKernel32.NewProc("LoadLibraryExW")
	procFreeLibrary   = ortKernel32.NewProc("FreeLibrary")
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

// nativePtr converts a C/DLL address outside the Go heap to unsafe.Pointer.
// Use only for read-only structures, error strings, and tensor buffers owned by onnxruntime.dll; this avoids a false positive from go vet's unsafeptr check.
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

// openORTTileSession loads DirectML.dll and onnxruntime.dll from the plugin directory and creates an inference session.
// Discover model input and output names and float32/float16 types.
// GPUAuto prefers a high-performance DX12 adapter. If DirectML is unavailable, use CPU inference.
func openORTTileSession(pluginDir, modelPath string, gpuID int) (tileSession, error) {
	// Prefer the plugin's DirectML.dll to avoid using an older System32 version.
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
		api:    (*[407]uintptr)(nativePtr(apiPtr)),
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
	st, _, _ = syscall.SyscallN(s.api[ortSlotGetAllocatorWithDefaultOptions], uintptr(unsafe.Pointer(&s.alloc)))
	if err := s.check(st, "GetAllocatorWithDefaultOptions"); err != nil {
		return nil, err
	}

	mpathW, err := syscall.UTF16PtrFromString(modelPath)
	if err != nil {
		return nil, err
	}

	dmlReady := false
	if gpuID != GPUCPU {
		if err := s.initSession(mpathW, true, gpuID); err == nil {
			dmlReady = true
		}
	}
	if !dmlReady {
		// When DirectML is unavailable or CPU mode is forced, fall back to CPUExecutionProvider.
		if err := s.initSession(mpathW, false, GPUCPU); err != nil {
			return nil, err
		}
	}
	if err := s.inspectIO(); err != nil {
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
				// Older DirectML without DML2 uses default adapter 0.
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

func (s *ortTileSession) inspectIO() error {
	var inNamePtr, outNamePtr uintptr
	st, _, _ := syscall.SyscallN(s.api[ortSlotSessionGetInputName], s.sess, 0, s.alloc, uintptr(unsafe.Pointer(&inNamePtr)))
	if err := s.check(st, "SessionGetInputName"); err != nil {
		return err
	}
	inName := cStringGo(inNamePtr)
	syscall.SyscallN(s.api[ortSlotAllocatorFree], s.alloc, inNamePtr)

	st, _, _ = syscall.SyscallN(s.api[ortSlotSessionGetOutputName], s.sess, 0, s.alloc, uintptr(unsafe.Pointer(&outNamePtr)))
	if err := s.check(st, "SessionGetOutputName"); err != nil {
		return err
	}
	outName := cStringGo(outNamePtr)
	syscall.SyscallN(s.api[ortSlotAllocatorFree], s.alloc, outNamePtr)

	inType, err := s.queryElemType(ortSlotSessionGetInputTypeInfo)
	if err != nil {
		return err
	}
	outType, err := s.queryElemType(ortSlotSessionGetOutputTypeInfo)
	if err != nil {
		return err
	}
	if inType != ortElemFloat && inType != ortElemFloat16 {
		return fmt.Errorf("upscale: unsupported ONNX input dtype %d", inType)
	}
	if outType != ortElemFloat && outType != ortElemFloat16 {
		return fmt.Errorf("upscale: unsupported ONNX output dtype %d", outType)
	}

	s.inNameBytes = cStringBytes(inName)
	s.outNameBytes = cStringBytes(outName)
	s.inElemType = inType
	s.outElemType = outType
	return nil
}

func (s *ortTileSession) queryElemType(slot int) (int32, error) {
	var typeInfo uintptr
	st, _, _ := syscall.SyscallN(s.api[slot], s.sess, 0, uintptr(unsafe.Pointer(&typeInfo)))
	if err := s.check(st, "GetTypeInfo"); err != nil {
		return 0, err
	}
	defer syscall.SyscallN(s.api[ortSlotReleaseTypeInfo], typeInfo)

	var tensorInfo uintptr
	st, _, _ = syscall.SyscallN(s.api[ortSlotCastTypeInfoToTensorInfo], typeInfo, uintptr(unsafe.Pointer(&tensorInfo)))
	if err := s.check(st, "CastTypeInfoToTensorInfo"); err != nil {
		return 0, err
	}
	var elemType int32
	st, _, _ = syscall.SyscallN(s.api[ortSlotGetTensorElementType], tensorInfo, uintptr(unsafe.Pointer(&elemType)))
	if err := s.check(st, "GetTensorElementType"); err != nil {
		return 0, err
	}
	return elemType, nil
}

func (s *ortTileSession) RunTile(ctx context.Context, inSide, _ int, inBuf, outBuf []float32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	shape := [4]int64{1, 3, int64(inSide), int64(inSide)}
	var inVal uintptr
	var st uintptr

	switch s.inElemType {
	case ortElemFloat:
		st, _, _ = syscall.SyscallN(
			s.api[ortSlotCreateTensorWithDataAsOrtValue],
			s.memInfo,
			uintptr(unsafe.Pointer(&inBuf[0])),
			uintptr(len(inBuf)*4),
			uintptr(unsafe.Pointer(&shape[0])),
			4,
			ortElemFloat,
			uintptr(unsafe.Pointer(&inVal)),
		)
	case ortElemFloat16:
		if len(s.inHalfScratch) != len(inBuf) {
			s.inHalfScratch = make([]uint16, len(inBuf))
		}
		for i, v := range inBuf {
			s.inHalfScratch[i] = float32ToFloat16(v)
		}
		st, _, _ = syscall.SyscallN(
			s.api[ortSlotCreateTensorWithDataAsOrtValue],
			s.memInfo,
			uintptr(unsafe.Pointer(&s.inHalfScratch[0])),
			uintptr(len(s.inHalfScratch)*2),
			uintptr(unsafe.Pointer(&shape[0])),
			4,
			ortElemFloat16,
			uintptr(unsafe.Pointer(&inVal)),
		)
	default:
		return fmt.Errorf("upscale: unsupported ONNX input dtype %d", s.inElemType)
	}
	if err := s.check(st, "CreateTensor"); err != nil {
		return err
	}
	defer syscall.SyscallN(s.api[ortSlotReleaseValue], inVal)

	inNames := [1]uintptr{uintptr(unsafe.Pointer(&s.inNameBytes[0]))}
	outNames := [1]uintptr{uintptr(unsafe.Pointer(&s.outNameBytes[0]))}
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
	runtime.KeepAlive(s.inHalfScratch)
	runtime.KeepAlive(shape)
	if err := s.check(st, "Run"); err != nil {
		return err
	}
	defer syscall.SyscallN(s.api[ortSlotReleaseValue], outputs[0])

	switch s.outElemType {
	case ortElemFloat:
		var outPtr *float32
		st, _, _ = syscall.SyscallN(s.api[ortSlotGetTensorMutableData], outputs[0], uintptr(unsafe.Pointer(&outPtr)))
		if err := s.check(st, "GetTensorMutableData"); err != nil {
			return err
		}
		copy(outBuf, unsafe.Slice(outPtr, len(outBuf)))
	case ortElemFloat16:
		var outPtr *uint16
		st, _, _ = syscall.SyscallN(s.api[ortSlotGetTensorMutableData], outputs[0], uintptr(unsafe.Pointer(&outPtr)))
		if err := s.check(st, "GetTensorMutableData"); err != nil {
			return err
		}
		src := unsafe.Slice(outPtr, len(outBuf))
		for i, h := range src {
			outBuf[i] = float16ToFloat32(h)
		}
	default:
		return fmt.Errorf("upscale: unsupported ONNX output dtype %d", s.outElemType)
	}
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

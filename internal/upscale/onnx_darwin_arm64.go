package upscale

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const coreMLRuntime = "libonnxruntime." + coreMLRuntimeVersion + ".dylib"

// Supported requires the runtime bundled and signed with the application.
var Supported = coreMLAvailable()

func coreMLAvailable() bool {
	version, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return false
	}
	major, _, _ := strings.Cut(version, ".")
	n, err := strconv.Atoi(major)
	if err != nil || n < 14 {
		return false
	}
	info, err := os.Stat(coreMLRuntimePath())
	return err == nil && info.Mode().IsRegular()
}

func coreMLRuntimePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), "..", "Resources", "upscale", coreMLRuntime)
}

type coreMLSession struct {
	library uintptr
	env     uintptr
	session uintptr
	alloc   uintptr
	input   uintptr
	inName  *byte
	outName *byte
	inHalf  []uint16
	outSide int

	errorMessage       func(uintptr) string
	releaseStatus      func(uintptr)
	releaseEnv         func(uintptr)
	releaseSession     func(uintptr)
	releaseValue       func(uintptr)
	releaseTensorShape func(uintptr)
	freeName           func(uintptr, *byte) uintptr
	tensorData         func(uintptr, *unsafe.Pointer) uintptr
	tensorShape        func(uintptr, *uintptr) uintptr
	dimCount           func(uintptr, *uintptr) uintptr
	dims               func(uintptr, *int64, uintptr) uintptr
	elemType           func(uintptr, *int32) uintptr
	run                func(uintptr, uintptr, **byte, *uintptr, uintptr, **byte, uintptr, *uintptr) uintptr
}

func openORTTileSession(pluginDir, modelPath string, gpuID int) (tileSession, error) {
	if gpuID != GPUAuto {
		return nil, errors.ErrUnsupported
	}
	return openCoreMLSession(coreMLRuntimePath(), pluginDir, modelPath)
}

func openCoreMLSession(libraryPath, pluginDir, modelPath string) (*coreMLSession, error) {
	lib, err := purego.Dlopen(libraryPath, purego.RTLD_LOCAL|purego.RTLD_NOW)
	if err != nil {
		return nil, fmt.Errorf("upscale: load Core ML runtime: %w", err)
	}
	s := &coreMLSession{library: lib}
	if err := s.open(pluginDir, modelPath); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *coreMLSession) open(pluginDir, modelPath string) error {
	symbol, err := purego.Dlsym(s.library, "OrtGetApiBase")
	if err != nil {
		return err
	}
	var getBase func() *[2]uintptr
	purego.RegisterFunc(&getBase, symbol)
	base := getBase()
	if base == nil {
		return errors.New("upscale: missing ONNX Runtime API base")
	}
	var getAPI func(uint32) *[ortSlotAppendExecutionProvider + 1]uintptr
	purego.RegisterFunc(&getAPI, base[0])
	api := getAPI(ortAPIVersion)
	if api == nil {
		return fmt.Errorf("upscale: missing ONNX Runtime API v%d", ortAPIVersion)
	}

	var createEnv func(int32, string, *uintptr) uintptr
	var createOptions func(*uintptr) uintptr
	var releaseOptions func(uintptr)
	var setThreads func(uintptr, int32) uintptr
	var fixDim func(uintptr, string, int64) uintptr
	var addConfig func(uintptr, string, string) uintptr
	var appendEP func(uintptr, string, **byte, **byte, uintptr) uintptr
	var createSession func(uintptr, string, uintptr, *uintptr) uintptr
	var getAllocator func(*uintptr) uintptr
	var inputName, outputName func(uintptr, uintptr, uintptr, **byte) uintptr
	var createTensor func(uintptr, *int64, uintptr, int32, *uintptr) uintptr

	purego.RegisterFunc(&s.errorMessage, api[ortSlotGetErrorMessage])
	purego.RegisterFunc(&createEnv, api[ortSlotCreateEnv])
	purego.RegisterFunc(&createSession, api[ortSlotCreateSession])
	purego.RegisterFunc(&s.run, api[ortSlotRun])
	purego.RegisterFunc(&createOptions, api[ortSlotCreateSessionOptions])
	purego.RegisterFunc(&setThreads, api[ortSlotSetIntraOpNumThreads])
	purego.RegisterFunc(&inputName, api[ortSlotSessionGetInputName])
	purego.RegisterFunc(&outputName, api[ortSlotSessionGetOutputName])
	purego.RegisterFunc(&createTensor, api[ortSlotCreateTensorAsOrtValue])
	purego.RegisterFunc(&s.tensorData, api[ortSlotGetTensorMutableData])
	purego.RegisterFunc(&s.elemType, api[ortSlotGetTensorElementType])
	purego.RegisterFunc(&s.dimCount, api[ortSlotGetDimensionsCount])
	purego.RegisterFunc(&s.dims, api[ortSlotGetDimensions])
	purego.RegisterFunc(&s.tensorShape, api[ortSlotGetTensorTypeAndShape])
	purego.RegisterFunc(&s.freeName, api[ortSlotAllocatorFree])
	purego.RegisterFunc(&getAllocator, api[ortSlotGetAllocatorWithDefaultOptions])
	purego.RegisterFunc(&s.releaseEnv, api[ortSlotReleaseEnv])
	purego.RegisterFunc(&s.releaseStatus, api[ortSlotReleaseStatus])
	purego.RegisterFunc(&s.releaseSession, api[ortSlotReleaseSession])
	purego.RegisterFunc(&s.releaseValue, api[ortSlotReleaseValue])
	purego.RegisterFunc(&s.releaseTensorShape, api[ortSlotReleaseTensorTypeAndShapeInfo])
	purego.RegisterFunc(&releaseOptions, api[ortSlotReleaseSessionOptions])
	purego.RegisterFunc(&fixDim, api[ortSlotAddFreeDimensionOverrideByName])
	purego.RegisterFunc(&addConfig, api[ortSlotAddSessionConfigEntry])
	purego.RegisterFunc(&appendEP, api[ortSlotAppendExecutionProvider])

	if err := s.check(createEnv(ortLogError, "sukimi-upscale", &s.env)); err != nil {
		return err
	}
	var opts uintptr
	if err := s.check(createOptions(&opts)); err != nil {
		return err
	}
	defer releaseOptions(opts)
	// With symbolic dimensions, DepthToSpace stays on the CPU and the model
	// needs much larger intermediate buffers. Fix both dimensions before ORT partitions the graph.
	for _, dim := range []string{"height", "width"} {
		if err := s.check(fixDim(opts, dim, coreMLTile)); err != nil {
			return err
		}
	}
	if err := s.check(setThreads(opts, 1)); err != nil {
		return err
	}
	if err := s.check(addConfig(opts, "session.disable_cpu_ep_fallback", "1")); err != nil {
		return err
	}
	keys := []*byte{cString("ModelFormat"), cString("RequireStaticInputShapes"), cString("MLComputeUnits")}
	values := []*byte{cString(coreMLModelFormat), cString("1"), cString(coreMLComputeUnits)}
	s.outSide = coreMLTile * coreMLScale
	if filepath.Base(modelPath) == filepath.Base(waifuFile) {
		s.outSide = swinV3OutTile
		keys = append(keys, cString("ModelCacheDirectory"))
		cache := filepath.Join(waifuCacheDir(filepath.Dir(pluginDir)), coreMLRuntimeVersion)
		values = append(values, cString(cache))
	}
	if err := s.check(appendEP(opts, "CoreML", &keys[0], &values[0], uintptr(len(keys)))); err != nil {
		return err
	}
	if err := s.check(createSession(s.env, modelPath, opts, &s.session)); err != nil {
		return err
	}
	if err := s.check(getAllocator(&s.alloc)); err != nil {
		return err
	}
	if err := s.check(inputName(s.session, 0, s.alloc, &s.inName)); err != nil {
		return err
	}
	if err := s.check(outputName(s.session, 0, s.alloc, &s.outName)); err != nil {
		return err
	}
	shape := [...]int64{1, 3, coreMLTile, coreMLTile}
	if err := s.check(createTensor(s.alloc, &shape[0], uintptr(len(shape)), ortElemFloat16, &s.input)); err != nil {
		return err
	}
	s.inHalf, err = s.tensorHalf(s.input, coreMLTile)
	return err
}

func cString(s string) *byte {
	return &append([]byte(s), 0)[0]
}

func (s *coreMLSession) check(status uintptr) error {
	if status == 0 {
		return nil
	}
	msg := strings.Clone(s.errorMessage(status))
	s.releaseStatus(status)
	return fmt.Errorf("upscale: Core ML: %s", msg)
}

func (s *coreMLSession) tensorHalf(value uintptr, side int) ([]uint16, error) {
	var info uintptr
	if err := s.check(s.tensorShape(value, &info)); err != nil {
		return nil, err
	}
	defer s.releaseTensorShape(info)
	var count uintptr
	if err := s.check(s.dimCount(info, &count)); err != nil {
		return nil, err
	}
	var kind int32
	if err := s.check(s.elemType(info, &kind)); err != nil {
		return nil, err
	}
	if count != 4 || kind != ortElemFloat16 {
		return nil, fmt.Errorf("upscale: unexpected Core ML tensor rank %d or element type %d", count, kind)
	}
	var shape [4]int64
	if err := s.check(s.dims(info, &shape[0], 4)); err != nil {
		return nil, err
	}
	if shape != [4]int64{1, 3, int64(side), int64(side)} {
		return nil, fmt.Errorf("upscale: unexpected Core ML tensor shape %v", shape)
	}
	var data unsafe.Pointer
	if err := s.check(s.tensorData(value, &data)); err != nil {
		return nil, err
	}
	return unsafe.Slice((*uint16)(data), 3*side*side), nil
}

func (s *coreMLSession) RunTile(ctx context.Context, inSide, outSide int, in, out []float32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if inSide != coreMLTile || outSide != s.outSide || len(in) != 3*inSide*inSide || len(out) != 3*outSide*outSide {
		return errors.New("upscale: invalid Core ML tile dimensions")
	}
	for i, v := range in {
		s.inHalf[i] = float32ToFloat16(v)
	}
	var result uintptr
	err := s.check(s.run(s.session, 0, &s.inName, &s.input, 1, &s.outName, 1, &result))
	if result != 0 {
		defer s.releaseValue(result)
	}
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	values, err := s.tensorHalf(result, outSide)
	if err != nil {
		return err
	}
	for i, v := range values {
		if v&0x7c00 == 0x7c00 {
			return errors.New("upscale: non-finite Core ML output")
		}
		out[i] = float16ToFloat32(v)
	}
	return nil
}

func (s *coreMLSession) Close() {
	if s.library == 0 {
		return
	}
	if s.input != 0 {
		s.releaseValue(s.input)
	}
	for _, name := range []*byte{s.inName, s.outName} {
		if name != nil {
			_ = s.check(s.freeName(s.alloc, name))
		}
	}
	if s.session != 0 {
		s.releaseSession(s.session)
	}
	if s.env != 0 {
		s.releaseEnv(s.env)
	}
	_ = purego.Dlclose(s.library)
	s.library = 0
}

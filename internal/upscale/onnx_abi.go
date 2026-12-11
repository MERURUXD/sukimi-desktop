//go:build windows || (darwin && arm64)

package upscale

const (
	ortAPIVersion  = 24
	ortLogError    = 3
	ortElemFloat16 = 10
)

// OrtApi ABI slots match onnxruntime_c_api.h in ONNX Runtime 1.24.4.
const (
	ortSlotGetErrorMessage                = 2
	ortSlotCreateEnv                      = 3
	ortSlotCreateSession                  = 7
	ortSlotRun                            = 9
	ortSlotCreateSessionOptions           = 10
	ortSlotSetSessionExecutionMode        = 13
	ortSlotDisableMemPattern              = 17
	ortSlotSetSessionGraphOptLevel        = 23
	ortSlotSetIntraOpNumThreads           = 24
	ortSlotSessionGetInputTypeInfo        = 33
	ortSlotSessionGetOutputTypeInfo       = 34
	ortSlotSessionGetInputName            = 36
	ortSlotSessionGetOutputName           = 37
	ortSlotCreateTensorAsOrtValue         = 48
	ortSlotCreateTensorWithDataAsOrtValue = 49
	ortSlotGetTensorMutableData           = 51
	ortSlotCastTypeInfoToTensorInfo       = 55
	ortSlotGetTensorElementType           = 60
	ortSlotGetDimensionsCount             = 61
	ortSlotGetDimensions                  = 62
	ortSlotGetTensorTypeAndShape          = 65
	ortSlotCreateCpuMemoryInfo            = 69
	ortSlotAllocatorFree                  = 76
	ortSlotGetAllocatorWithDefaultOptions = 78
	ortSlotReleaseEnv                     = 92
	ortSlotReleaseStatus                  = 93
	ortSlotReleaseMemoryInfo              = 94
	ortSlotReleaseSession                 = 95
	ortSlotReleaseValue                   = 96
	ortSlotReleaseTypeInfo                = 98
	ortSlotReleaseTensorTypeAndShapeInfo  = 99
	ortSlotReleaseSessionOptions          = 100
	ortSlotAddFreeDimensionOverrideByName = 124
	ortSlotAddSessionConfigEntry          = 130
	ortSlotGetExecutionProviderApi        = 195
	ortSlotAppendExecutionProvider        = 216
)

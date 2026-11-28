package upscale

import (
	"slices"
	"strings"
	"testing"
)

func TestBuildNCNNArgsGPUAutoOmitsFlag(t *testing.T) {
	spec := ModelSpec{Scale: 2, Noise: 1}
	auto := buildNCNNArgs("in.png", "out.webp", spec, "models-cunet", GPUAuto)
	if slices.Contains(auto, "-g") {
		t.Fatalf("GPUAuto 不应传入 -g 参数，实际 %v", auto)
	}

	gpu0 := buildNCNNArgs("in.png", "out.webp", spec, "models-cunet", 0)
	idx := slices.Index(gpu0, "-g")
	if idx < 0 || idx+1 >= len(gpu0) || gpu0[idx+1] != "0" {
		t.Fatalf("指定 gpu 0 时应传入 -g 0，实际 %v", gpu0)
	}

	cpu := buildNCNNArgs("in.png", "out.webp", spec, "models-cunet", GPUCPU)
	idx = slices.Index(cpu, "-g")
	if idx < 0 || idx+1 >= len(cpu) || cpu[idx+1] != "-1" {
		t.Fatalf("GPUCPU 时应传入 -g -1，实际 %v", cpu)
	}
}

func TestSummarizeNCNNStderrFiltersDeviceListing(t *testing.T) {
	devOnly := "[0 NVIDIA GeForce RTX 3060 Laptop GPU]  queueC=2[8]\n[1 Intel(R) Iris(R) Xe Graphics]  queueC=0[1]\n"
	if got := summarizeNCNNStderr(devOnly); got != "" {
		t.Fatalf("纯设备列表应被滤除，实际 %q", got)
	}

	mixed := devOnly + "vkAllocateMemory failed -2\ninvalid image input\n"
	got := summarizeNCNNStderr(mixed)
	if strings.Contains(got, "RTX 3060") || !strings.Contains(got, "vkAllocateMemory failed -2") {
		t.Fatalf("摘要未保留真实错误信息：%q", got)
	}
}

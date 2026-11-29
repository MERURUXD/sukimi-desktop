package upscale

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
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

// rgbaPNG 手写一张声明 RGBA（色彩类型 6）的 PNG：Go 的编码器遇到全不透明图像会改写成 RGB，造不出这种输入。
func rgbaPNG(t *testing.T, w, h int, alpha byte) []byte {
	t.Helper()
	var raw bytes.Buffer
	for range h {
		raw.WriteByte(0)
		for range w {
			raw.Write([]byte{255, 255, 255, alpha})
		}
	}
	var idat bytes.Buffer
	zw := zlib.NewWriter(&idat)
	zw.Write(raw.Bytes())
	zw.Close()

	var out bytes.Buffer
	out.WriteString("\x89PNG\r\n\x1a\n")
	chunk := func(typ string, data []byte) {
		binary.Write(&out, binary.BigEndian, uint32(len(data)))
		body := append([]byte(typ), data...)
		out.Write(body)
		binary.Write(&out, binary.BigEndian, crc32.ChecksumIEEE(body))
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(h))
	ihdr[8], ihdr[9] = 8, 6
	chunk("IHDR", ihdr)
	chunk("IDAT", idat.Bytes())
	chunk("IEND", nil)
	return out.Bytes()
}

func TestDropOpaqueAlphaWritesRGB(t *testing.T) {
	const colorTypeAt = 25 // 签名 8 + 长度 4 + "IHDR" 4 + 宽高 8 + 位深 1
	in := rgbaPNG(t, 30, 20, 255)
	if in[colorTypeAt] != 6 {
		t.Fatalf("测试输入应为 RGBA PNG，色彩类型 %d", in[colorTypeAt])
	}
	out, ok := dropOpaqueAlpha(in)
	if !ok {
		t.Fatal("全不透明的 RGBA PNG 应去掉透明通道")
	}
	if out[colorTypeAt] != 2 {
		t.Fatalf("输出应为 RGB PNG，色彩类型 %d", out[colorTypeAt])
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil || img.Bounds().Dx() != 30 || img.Bounds().Dy() != 20 {
		t.Fatalf("输出解不开或尺寸不对：%v %v", err, img)
	}

	if _, ok := dropOpaqueAlpha(rgbaPNG(t, 30, 20, 128)); ok {
		t.Fatal("真透明的图不应去掉透明通道")
	}
	var rgb bytes.Buffer
	png.Encode(&rgb, image.NewGray(image.Rect(0, 0, 4, 4)))
	if _, ok := dropOpaqueAlpha(rgb.Bytes()); ok {
		t.Fatal("本来就不带透明通道的图应原样送入")
	}
}

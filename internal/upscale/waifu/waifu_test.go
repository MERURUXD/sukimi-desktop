package waifu

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"testing"
)

func TestRejectUnknownExport(t *testing.T) {
	if _, err := Convert([]byte("untrusted")); err == nil {
		t.Fatal("accepted unknown export")
	}
}

func TestExportPrecision(t *testing.T) {
	for x, want := range map[float32]uint16{0: 0, 1: 0x3c00, 1 + 1.0/2048: 0x3c00, 1 + 3.0/2048: 0x3c02, 1e-12: 2, -math.MaxFloat32: 0xfb53} {
		if got := half(math.Float32bits(x)); got != want {
			t.Fatalf("half(%g) = %x, want %x", x, got, want)
		}
	}
}

func TestShiftedKeyMask(t *testing.T) {
	g := &graph{}
	g.mask()
	data := fields(fields(g.body, 5)[0], 9)[0]
	var valid int
	for i := range len(data) / 2 {
		w, k := i/64, i%64
		x, y := w%17*8+k%8-4, w/17*8+k/8-4
		v := binary.LittleEndian.Uint16(data[i*2:])
		if x >= 0 && x < 128 && y >= 0 && y < 128 {
			valid++
			if v != 0 {
				t.Fatalf("masked image pixel (%d,%d)", x, y)
			}
		} else if v != 0xfb53 {
			t.Fatalf("unmasked padding (%d,%d)", x, y)
		}
	}
	if valid != 128*128 {
		t.Fatalf("valid keys = %d", valid)
	}
}

// The optional fixture is the unmodified noise1_scale2x.onnx member.
// Pin the exact graph and parameters exercised by the device parity check.
func TestWaifuExport(t *testing.T) {
	path := os.Getenv("SUKIMI_WAIFU_ONNX")
	if path == "" {
		t.Skip("set SUKIMI_WAIFU_ONNX to check the upstream export")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Convert(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != "7d895460926b41545fa7faf06dbfd98a9afc69bb0a15513b935cbf9d6fadd74d" {
		t.Fatalf("unverified Core ML graph: %s", got)
	}
}

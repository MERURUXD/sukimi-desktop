package upscale

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"

	"github.com/MERURUXD/sukimi-desktop/internal/upscale/waifu"
)

// Core ML recompiles when its compiled package moves, even with the same
// ORT cache key. Keep it outside the plugin's atomic directory swap.
func waifuCacheDir(root string) string {
	return filepath.Join(root, ".coreml-waifu")
}

func prepareWaifu(ctx context.Context, dir, path string) error {
	source, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	model, err := waifu.Convert(source)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	if err := os.WriteFile(path, model, 0600); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var input bytes.Buffer
	sample := image.NewGray(image.Rect(0, 0, 32, 16))
	for i := range sample.Pix {
		if i%32 >= 16 {
			sample.Pix[i] = 255
		}
	}
	if err := png.Encode(&input, sample); err != nil {
		return err
	}
	runner := NewONNXRunner(nil, GPUAuto)
	defer runner.Close()
	data, err := runner.inferOne(ctx, dir, path, defaultWaifu2xV3TileParams(), input.Bytes())
	if err != nil {
		return err
	}
	out, err := png.Decode(bytes.NewReader(data))
	if err != nil || out.Bounds() != image.Rect(0, 0, 64, 32) {
		return errors.New("upscale: invalid Waifu2x probe output")
	}
	dark, _, _, _ := out.At(12, 16).RGBA()
	light, _, _, _ := out.At(52, 16).RGBA()
	if dark > 0x4000 || light < 0xc000 {
		return errors.New("upscale: Waifu2x probe lost contrast")
	}
	return nil
}

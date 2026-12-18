package app

import (
	"bytes"
	"errors"
	"image"

	// Page images can be BMP or WebP. Register decoders here since MyGo 1.0 only brings PNG, JPEG, and GIF.
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// maxImagePixels limits a full decode (about 256 MB in RGBA); the longest expected strip pages fit below it.
// Treat oversized images as undecodable to cap memory use. Server file reads have a separate byte cap (backend.MaxFileBytes).
const maxImagePixels = 64_000_000

var errImageTooLarge = errors.New("image exceeds the size limit")

// checkImagePixels checks dimensions from the header. Pass formats the standard decoder does not recognize, such as AVIF, to MyGo for decoding.
func checkImagePixels(data []byte) error {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return errImageTooLarge
	}
	return nil
}

// decodeImage checks dimensions before a full standard-library decode. conventions_test keeps app-level decodes on this path.
func decodeImage(data []byte) (image.Image, error) {
	if err := checkImagePixels(data); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

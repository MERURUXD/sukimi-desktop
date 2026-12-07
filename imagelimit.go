package main

import (
	"bytes"
	"errors"
	"image"

	// 页图可能是 BMP 或 WebP。解码器由应用自己注册，不指望 mygo 顺带带上（1.0 起只认 PNG / JPEG / GIF）。
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// maxImagePixels 是解码一张图的像素上限（整图 RGBA 约 256 MB）：最长的长条页也在其下，
// 超过的按解不开处理，免得一张异常或恶意的图吃光内存。服务端取文件另有字节上限（backend.MaxFileBytes）。
const maxImagePixels = 64_000_000

var errImageTooLarge = errors.New("图片尺寸过大")

// checkImagePixels 只读图头判断尺寸。标准库认不出的格式（如 AVIF）放行，交给 mygo 解码报错。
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

// decodeImage 先查尺寸再用标准库整图解码；根包里解码图片都走这里（conventions_test 守着）。
func decodeImage(data []byte) (image.Image, error) {
	if err := checkImagePixels(data); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

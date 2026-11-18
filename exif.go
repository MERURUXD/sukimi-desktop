package main

import (
	"bytes"
	"encoding/binary"
	"image"
)

// exifOrientation 读 JPEG EXIF 的 Orientation（1~8），没有或读不出时按 1（不用转）。
// 标准库 image/jpeg 不理会这个标记，自己解码的图都要按它转正。
func exifOrientation(jpg []byte) int {
	if len(jpg) < 4 || jpg[0] != 0xff || jpg[1] != 0xd8 {
		return 1
	}
	for p := 2; p+4 <= len(jpg) && jpg[p] == 0xff; {
		marker, n := jpg[p+1], int(binary.BigEndian.Uint16(jpg[p+2:]))
		if marker == 0xda || n < 2 || p+2+n > len(jpg) { // 到图像数据了，或者段长不对
			return 1
		}
		if seg := jpg[p+4 : p+2+n]; marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		p += 2 + n
	}
	return 1
}

func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder = binary.BigEndian
	if t[0] == 'I' {
		order = binary.LittleEndian
	}
	at := int(order.Uint32(t[4:]))
	if at < 8 || at+2 > len(t) {
		return 1
	}
	count := int(order.Uint16(t[at:]))
	for i := range count {
		e := at + 2 + 12*i
		if e+12 > len(t) {
			return 1
		}
		if order.Uint16(t[e:]) == 0x0112 {
			if v := int(order.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// orientNRGBA 按 EXIF 方向把存储的像素转成该显示的样子；5~8 宽高互换。
func orientNRGBA(src *image.NRGBA, o int) *image.NRGBA {
	if o <= 1 || o > 8 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for sy := range h {
		row := src.Pix[sy*src.Stride:]
		for sx := range w {
			var x, y int
			switch o {
			case 2: // 水平镜像
				x, y = w-1-sx, sy
			case 3: // 转 180°
				x, y = w-1-sx, h-1-sy
			case 4: // 垂直镜像
				x, y = sx, h-1-sy
			case 5: // 沿主对角线翻转
				x, y = sy, sx
			case 6: // 顺时针 90°
				x, y = h-1-sy, sx
			case 7: // 沿副对角线翻转
				x, y = h-1-sy, w-1-sx
			case 8: // 逆时针 90°
				x, y = sy, w-1-sx
			}
			copy(dst.Pix[y*dst.Stride+4*x:y*dst.Stride+4*x+4], row[4*sx:4*sx+4])
		}
	}
	return dst
}

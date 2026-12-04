package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"testing"
)

func TestDecodeImageRejectsHugeDimensions(t *testing.T) {
	var small bytes.Buffer
	if err := png.Encode(&small, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeImage(small.Bytes()); err != nil {
		t.Fatalf("小图应能解码：%v", err)
	}
	// 只改图头里的宽高：解码前就该按尺寸拒掉，不会真去分配
	huge := bytes.Clone(small.Bytes())
	copy(huge[16:24], []byte{0, 0, 0x27, 0x10, 0, 0, 0x27, 0x10}) // 10000×10000
	binary.BigEndian.PutUint32(huge[29:33], crc32.ChecksumIEEE(huge[12:29]))
	if _, err := decodeImage(huge); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("1 亿像素应报 errImageTooLarge，得到 %v", err)
	}
	if _, err := decodePage(huge); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("阅读器页也应按尺寸拒掉，得到 %v", err)
	}
}

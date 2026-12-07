//go:build mygo1pending

package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"go/parser"
	"go/token"
	"hash/crc32"
	"image"
	"image/png"
	"strconv"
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

func TestDecodePageReadsBMPAndWebP(t *testing.T) {
	for format, b64 := range map[string]string{
		"bmp":  "Qk06AAAAAAAAADYAAAAoAAAAAQAAAAEAAAABABgAAAAAAAQAAAATCwAAEwsAAAAAAAAAAAAA////AA==",
		"webp": "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==",
	} {
		data, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodePage(data); err != nil {
			t.Errorf("%s 页图应能解码：%v", format, err)
		}
	}
	// 别的测试也引入了 bmp 包，上面的解码在测试里总能成功，发布的程序是否注册只能查源码。
	file, err := parser.ParseFile(token.NewFileSet(), "imagelimit.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	imported := map[string]bool{}
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		imported[path] = true
	}
	for _, path := range []string{"golang.org/x/image/bmp", "golang.org/x/image/webp"} {
		if !imported[path] {
			t.Errorf("imagelimit.go 应引入 %s 以注册解码器", path)
		}
	}
}

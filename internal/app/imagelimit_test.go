package app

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
		t.Fatalf("Small image should decode successfully: %v", err)
	}
	// Change only the image header dimensions. The size check must reject it before decoding or allocating pixels.
	huge := bytes.Clone(small.Bytes())
	copy(huge[16:24], []byte{0, 0, 0x27, 0x10, 0, 0, 0x27, 0x10}) // 10000×10000
	binary.BigEndian.PutUint32(huge[29:33], crc32.ChecksumIEEE(huge[12:29]))
	if _, err := decodeImage(huge); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("A 100-million-pixel image should return errImageTooLarge; got %v", err)
	}
	if _, err := decodePage(huge); !errors.Is(err, errImageTooLarge) {
		t.Fatalf("Reader page should also be rejected by size; got %v", err)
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
			t.Errorf("%s page image should decode successfully: %v", format, err)
		}
	}
	// Other tests import bmp too, so decoding above always succeeds in tests. Verify its registration in the shipped app from source.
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
			t.Errorf("imagelimit.go should import %s to register its decoder", path)
		}
	}
}

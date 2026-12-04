package backend

import (
	"bytes"
	"errors"
	"testing"
)

func TestReadFileStopsAtLimit(t *testing.T) {
	if b, err := ReadFile(bytes.NewReader(make([]byte, MaxFileBytes))); err != nil || len(b) != MaxFileBytes {
		t.Fatalf("正好到上限应读完：%d, %v", len(b), err)
	}
	if _, err := ReadFile(bytes.NewReader(make([]byte, MaxFileBytes+1))); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("超过上限应报 ErrFileTooLarge，得到 %v", err)
	}
}

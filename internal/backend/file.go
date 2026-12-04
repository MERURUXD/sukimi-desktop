package backend

import (
	"errors"
	"io"
)

// MaxFileBytes 是从服务端取一个文件（封面、页图、图标）的上限。长条漫画的单页也远在其下；
// 超过的不读进内存，免得一个异常或恶意的响应吃光内存。
const MaxFileBytes = 64 << 20

var ErrFileTooLarge = errors.New("服务端文件过大")

// ReadFile 读完 r，超过 MaxFileBytes 时报 ErrFileTooLarge。
func ReadFile(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileBytes {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

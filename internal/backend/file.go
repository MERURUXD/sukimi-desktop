package backend

import (
	"errors"
	"io"
)

// MaxFileBytes 是从服务端取一个文件（封面、页图、图标）的上限。长条漫画的单页也远在其下；
// 超过的不读进内存，免得一个异常或恶意的响应吃光内存。
const MaxFileBytes = 64 << 20

// MaxResponseBytes 是一个普通响应体（GraphQL / REST 的 JSON 回复，以及文件）的上限。
// 上万本的书库列表也只有十来 MB；与文件上限取同一个值，取文件时仍由 ReadFile 报 ErrFileTooLarge。
// 备份上传下载与事件流另有各自的上限，不走它。
const MaxResponseBytes = MaxFileBytes

var (
	ErrFileTooLarge     = errors.New("服务端文件过大")
	ErrResponseTooLarge = errors.New("服务端响应过大")
)

// ReadFile 读完 r，超过 MaxFileBytes 时报 ErrFileTooLarge。
func ReadFile(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if errors.Is(err, ErrResponseTooLarge) {
		return nil, ErrFileTooLarge
	}
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileBytes {
		return nil, ErrFileTooLarge
	}
	return data, nil
}

// LimitBody 让响应体最多读出 MaxResponseBytes 字节，再往后读报 ErrResponseTooLarge。
// JSON 解码器会把整个响应读进内存，服务端不受信时得在传输层就截住。
func LimitBody(body io.ReadCloser) io.ReadCloser {
	return &limitedBody{ReadCloser: body, left: MaxResponseBytes}
}

type limitedBody struct {
	io.ReadCloser
	left int64 // 还能读的字节数；超了之后为 -1
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left < 0 {
		return 0, ErrResponseTooLarge
	}
	// 多读一个字节才分得清“正好读完”和“超了”
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.ReadCloser.Read(p)
	if int64(n) > b.left {
		n, b.left = int(b.left), -1
		return n, ErrResponseTooLarge
	}
	b.left -= int64(n)
	return n, err
}

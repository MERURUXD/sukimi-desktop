package suwayomi

// 请求可能含有凭据。保留错误链供调用方判断，错误文本只显示安全的分类。
type categorizedRequestError struct {
	kind  error
	cause error
}

func (e categorizedRequestError) Error() string        { return e.kind.Error() }
func (e categorizedRequestError) Is(target error) bool { return e.kind == target }
func (e categorizedRequestError) Unwrap() error        { return e.cause }

//go:build !windows && !(darwin && arm64)

package upscale

import "errors"

// Supported 说明本系统有没有推理实现。
const Supported = false

func openORTTileSession(_, _ string, _ int) (tileSession, error) {
	return nil, errors.ErrUnsupported
}

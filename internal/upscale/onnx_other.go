//go:build !windows

package upscale

import "errors"

func openORTTileSession(_, _ string, _ int) (tileSession, error) {
	return nil, errors.ErrUnsupported
}

//go:build !windows && !(darwin && arm64)

package upscale

import "errors"

// Supported reports whether this platform implements inference.
const Supported = false

func openORTTileSession(_, _ string, _ int) (tileSession, error) {
	return nil, errors.ErrUnsupported
}

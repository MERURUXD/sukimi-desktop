//go:build !windows

package upscale

import "os/exec"

func hideWindow(*exec.Cmd) {}

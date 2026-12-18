//go:build !darwin

package app

// restartStaleWidgets has nothing to do without macOS desktop widgets.
func restartStaleWidgets(func(kind string)) {}

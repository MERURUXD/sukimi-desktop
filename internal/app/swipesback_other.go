//go:build !darwin

package app

// systemSwipesBack is false where MyGo does not turn a touchpad swipe into going back.
func systemSwipesBack() bool { return false }

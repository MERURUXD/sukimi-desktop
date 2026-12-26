package app

import "github.com/ebitengine/purego/objc"

// setWindowLights fades the close, minimize and zoom buttons of an NSWindow, and hides them at zero, so that they take no
// clicks. MyGo can only leave them out as it creates a window. Hidden, Command+W and Command+M still work. Call it on
// the main thread.
//
// It fades the view around the title bar rather than the buttons: on every change of a button's own alpha or visibility
// AppKit lays the buttons out again, and moves them away from where MyGo put them.
func setWindowLights(window uintptr, alpha float32) {
	if window == 0 {
		return
	}
	v := objc.Send[objc.ID](objc.ID(window), objc.RegisterName("standardWindowButton:"), 0)
	for range 2 { // The button's title bar, and its container.
		if v != 0 {
			v = v.Send(objc.RegisterName("superview"))
		}
	}
	if v == 0 {
		return
	}
	v.Send(objc.RegisterName("setAlphaValue:"), float64(alpha))
	v.Send(objc.RegisterName("setHidden:"), alpha <= 0)
}

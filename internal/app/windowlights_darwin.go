package app

import "github.com/ebitengine/purego/objc"

// setWindowLights fades the close, minimize and zoom buttons of an NSWindow, and hides them at zero, so that they take no
// clicks. MyGo can only leave them out as it creates a window. Hidden, Command+W and Command+M still work. Call it on
// the main thread.
func setWindowLights(window uintptr, alpha float32) {
	if window == 0 {
		return
	}
	for i := range 3 {
		b := objc.Send[objc.ID](objc.ID(window), objc.RegisterName("standardWindowButton:"), i)
		if b == 0 {
			continue
		}
		b.Send(objc.RegisterName("setAlphaValue:"), float64(alpha))
		b.Send(objc.RegisterName("setHidden:"), alpha <= 0)
	}
}

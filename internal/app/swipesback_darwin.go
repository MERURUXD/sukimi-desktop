package app

import "github.com/ebitengine/purego/objc"

// systemSwipesBack reads whether two fingers swipe between pages (System Settings, Trackpad, More Gestures), as MyGo does.
// With three fingers or the gesture off, a two-finger scroll never goes back. Call it on the main thread.
func systemSwipesBack() bool {
	return objc.Send[bool](objc.ID(objc.GetClass("NSEvent")), objc.RegisterName("isSwipeTrackingFromScrollEventsEnabled"))
}

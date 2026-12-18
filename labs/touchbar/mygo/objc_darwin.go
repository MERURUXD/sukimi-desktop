package main

import (
	"bufio"
	"fmt"
	"log"

	"github.com/ebitengine/purego/objc"
)

// pureGo builds the bar through the Objective-C runtime without Swift to test the other integration path.
func (s *spike) pureGo(in *bufio.Reader) {
	fired := 0
	var button objc.ID
	s.main(func() {
		if err := s.sub.Close(); err != nil {
			log.Print(err)
		}
		class, err := objc.RegisterClass("TouchBarLabTarget", objc.GetClass("NSObject"), nil, nil, []objc.MethodDef{{
			Cmd: objc.RegisterName("fire:"),
			Fn:  func(objc.ID, objc.SEL, objc.ID) { fired++ },
		}})
		if err != nil {
			log.Print(err)
			return
		}
		sel := objc.RegisterName
		str := func(v string) objc.ID {
			return objc.ID(objc.GetClass("NSString")).Send(sel("stringWithUTF8String:"), v+"\x00")
		}
		id := str("pure.button")
		target := objc.ID(class).Send(sel("new"))
		button = objc.ID(objc.GetClass("NSButton")).Send(sel("buttonWithTitle:target:action:"), str("纯 Go 按钮"), target, sel("fire:"))
		item := objc.ID(objc.GetClass("NSCustomTouchBarItem")).Send(sel("alloc")).Send(sel("initWithIdentifier:"), id)
		item.Send(sel("setView:"), button)
		bar := objc.ID(objc.GetClass("NSTouchBar")).Send(sel("new"))
		bar.Send(sel("setTemplateItems:"), objc.ID(objc.GetClass("NSSet")).Send(sel("setWithObject:"), item))
		bar.Send(sel("setDefaultItemIdentifiers:"), objc.ID(objc.GetClass("NSArray")).Send(sel("arrayWithObject:"), id))
		objc.ID(s.win.NativeHandle()).Send(sel("setTouchBar:"), bar)
	})
	fmt.Println("@begin G12-pure-go")
	// performClick: invokes the button's own target and action, as a click would.
	s.main(func() { button.Send(objc.RegisterName("performClick:"), 0) })
	s.capture(in, "G12-pure-go", map[string]any{"fired": fired})
}

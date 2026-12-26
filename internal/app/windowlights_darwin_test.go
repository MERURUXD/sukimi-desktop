package app

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const lightsProbeEnv = "SUKIMI_LIGHTS_PROBE"

// AppKit works only on the main thread, where a test never runs but init does, so the test starts itself again as a probe.
func init() {
	if os.Getenv(lightsProbeEnv) == "" {
		return
	}
	probeWindowLights()
	os.Exit(0)
}

type probePoint struct{ X, Y float64 }
type probeRect struct{ Origin, Size probePoint }

func probeWindowLights() {
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		fmt.Println("skip:", err)
		return
	}
	sel := objc.RegisterName
	objc.ID(objc.GetClass("NSApplication")).Send(sel("sharedApplication"))
	// Titled, closable, miniaturizable, resizable, with full-size content. Never shown.
	win := objc.ID(objc.GetClass("NSWindow")).Send(sel("alloc")).Send(sel("initWithContentRect:styleMask:backing:defer:"),
		probeRect{Size: probePoint{700, 400}}, uint(1|2|4|8|1<<15), uint(2), false)
	if win == 0 {
		fmt.Println("skip: no window")
		return
	}
	button := func(i int) objc.ID { return win.Send(sel("standardWindowButton:"), i) }
	// As MyGo places them.
	for i := range 3 {
		button(i).Send(sel("setFrameOrigin:"), probePoint{float64(32 + 23*i), 9})
	}
	print := func() {
		var at []string
		for i := range 3 {
			f := objc.Send[probeRect](button(i), sel("frame"))
			at = append(at, fmt.Sprint(f.Origin))
		}
		fmt.Println(strings.Join(at, " "))
	}
	print()
	for _, alpha := range []float32{0.6, 0.2, 0, 0.3, 1} {
		setWindowLights(uintptr(win), alpha)
		print()
	}
	fmt.Println("hidden", objc.Send[bool](button(0), sel("isHiddenOrHasHiddenAncestor")))
	setWindowLights(uintptr(win), 0)
	fmt.Println("hidden", objc.Send[bool](button(0), sel("isHiddenOrHasHiddenAncestor")))
}

// Fading the window buttons must leave them where MyGo put them.
func TestWindowLightsStayInPlace(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), lightsProbeEnv+"=1")
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("the probe failed: %v\n%s", err, b)
	}
	if strings.HasPrefix(string(b), "skip") {
		t.Skip(string(b))
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 8 {
		t.Fatalf("the probe said:\n%s", b)
	}
	for _, l := range lines[1:6] {
		if l != lines[0] {
			t.Errorf("the buttons went from %s to %s", lines[0], l)
		}
	}
	if lines[6] != "hidden false" || lines[7] != "hidden true" {
		t.Errorf("shown and then hidden, the buttons report %q", lines[6:])
	}
}

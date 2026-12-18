// mygo combines a native MyGo window with a Swift Touch Bar module for an integration experiment.
//
// Build and launch with go run ./labs/touchbar -mygo. With -capture, pause at each state for the Lab's capture driver.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/MERURUXD/sukimi-desktop/labs/touchbar/mygo/bridge"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var (
	auto    = flag.Bool("auto", false, "run the lifecycle experiment automatically")
	logPath = flag.String("log", "", "write event records to this JSON Lines file")
)

type spike struct {
	win   *mygo.Window
	bar   bridge.Bar
	sub   io.Closer
	page  *ui.Signal[int]
	last  *ui.Signal[string]
	text  *ui.Signal[string]
	field ui.Element

	mu        sync.Mutex
	out       *os.File
	latencies []float64
}

func (s *spike) record(event string, fields map[string]any) {
	if fields == nil {
		fields = map[string]any{}
	}
	fields["event"] = event
	s.mu.Lock()
	defer s.mu.Unlock()
	line, err := json.Marshal(fields)
	if err != nil {
		return
	}
	if s.out != nil {
		fmt.Fprintf(s.out, "%s\n", line)
	}
	if !*auto {
		fmt.Printf("%s\n", line)
	}
}

func (s *spike) onEvent(e bridge.Event) {
	if e.Kind == "simulated" {
		s.latencies = append(s.latencies, s.bar.Uptime()-e.At)
		return
	}
	s.record("touchbar", map[string]any{"kind": e.Kind, "page": e.Page, "delayMs": s.bar.Uptime() - e.At})
	s.last.Set(fmt.Sprintf("%s %d", e.Kind, e.Page))
	// Turn the page on release only; send the page number back through Go state.
	if e.Kind == "commit" {
		s.page.Set(e.Page)
		s.bar.SetPage(e.Page)
	}
}

func (s *spike) view() {
	ui.Text(func() string { return fmt.Sprintf("第 %d 页 · 最近事件：%s", s.page.Get(), s.last.Get()) })
	input := ui.TextInput(s.text)
	input.Placeholder("在这里输入，观察 Touch Bar 是否被文本栏占用")
	s.field = input.Element
}

func main() {
	flag.Parse()
	s := &spike{page: ui.NewSignal(1), last: ui.NewSignal("无"), text: ui.NewSignal("")}
	if *logPath != "" {
		f, err := os.Create(*logPath)
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		s.out = f
	}
	mygo.App.WhenReady(func() {
		bar, err := bridge.NewBar()
		if err != nil {
			log.Fatal(err)
		}
		s.bar = bar
		s.win = mygo.NewWindow(mygo.WindowOptions{Title: "Touch Bar × MyGo", Width: 520, Height: 200, Content: ui.View(s.view)})
		s.sub = bar.Attach(s.win, s.onEvent)
		s.win.Focus()
		if *auto {
			go s.drive()
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

func (s *spike) main(fn func()) { mygo.RunOnMain(fn) }

func (s *spike) update(fn func()) { s.main(func() { s.win.Update(fn) }) }

// capture reports system-side state and waits for the driver to finish capturing it.
func (s *spike) capture(stdin *bufio.Reader, name string, extra map[string]any) {
	time.Sleep(900 * time.Millisecond)
	var st bridge.State
	var focused bool
	s.main(func() { st, focused = s.bar.State(s.win), s.field.Focused() })
	fields := map[string]any{"capture": name, "state": st, "inputFocused": focused}
	for k, v := range extra {
		fields[k] = v
	}
	s.record("measure", fields)
	fmt.Println("@capture " + name)
	_, _ = stdin.ReadString('\n')
}

func (s *spike) drive() {
	in := bufio.NewReader(os.Stdin)
	step := func(name string, action func()) {
		fmt.Println("@begin " + name)
		if action != nil {
			action()
		}
		s.capture(in, name, nil)
	}
	time.Sleep(time.Second)
	step("G1-attached", nil)
	step("G2-input-focused", func() { s.update(func() { s.field.Focus() }) })
	step("G3-input-typed", func() { s.update(func() { s.text.Set("中文输入 abc") }) })
	step("G4-push-page", func() { s.update(func() { s.page.Set(30); s.bar.SetPage(30) }) })
	step("G5-fullscreen", func() { s.win.SetFullScreen(true); time.Sleep(2 * time.Second) })
	step("G6-windowed", func() { s.win.SetFullScreen(false); time.Sleep(2 * time.Second) })
	step("G7-hidden", func() { s.win.Hide() })
	step("G8-shown", func() { s.win.Show(); s.win.Focus() })
	s.latency()
	s.pixels(in)
	step("G10-detached", func() {
		s.main(func() {
			s.bar.SetPixels(nil, 0, 0)
			if err := s.sub.Close(); err != nil {
				log.Print(err)
			}
		})
	})
	step("G11-reattached", func() { s.main(func() { s.sub = s.bar.Attach(s.win, s.onEvent) }) })
	s.pureGo(in)
	fmt.Println("@done")
	mygo.App.Quit()
}

// latency measures Swift callback delivery to Go and synchronous calls from Go to Swift.
func (s *spike) latency() {
	const n = 200
	// Space simulated events apart to measure individual Swift-to-Go callback delivery rather than queueing delay in a burst.
	s.main(func() { s.latencies = nil })
	for range n {
		s.main(func() { s.bar.Simulate(1) })
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	var got []float64
	var call time.Duration
	s.main(func() {
		got = slices.Clone(s.latencies)
		start := time.Now()
		for i := range n {
			s.bar.SetPage(1 + i%40)
		}
		call = time.Since(start) / n
	})
	slices.Sort(got)
	if len(got) == 0 {
		s.record("latency", map[string]any{"delivered": 0})
		return
	}
	s.record("latency", map[string]any{"delivered": len(got), "callbackP50ms": got[len(got)/2], "callbackP95ms": got[len(got)*95/100],
		"callbackMaxms": got[len(got)-1], "goToSwiftUs": float64(call.Nanoseconds()) / 1000})
}

// pixels pushes a full-bar frame from Go at 60 Hz to measure the per-frame cost.
func (s *spike) pixels(in *bufio.Reader) {
	const w, h, frames = 1370, 60, 300
	buf := make([]byte, w*h*4)
	paint := func(frame int) {
		for y := range h {
			for x := range w {
				i := (y*w + x) * 4
				buf[i], buf[i+1], buf[i+2], buf[i+3] = byte(x+frame*6), byte(y*4), byte(255-x/6), 255
			}
		}
	}
	fmt.Println("@begin G9-go-pixels")
	var paintSum, sendSum time.Duration
	tick := time.NewTicker(time.Second / 60)
	defer tick.Stop()
	for f := range frames {
		<-tick.C
		start := time.Now()
		paint(f)
		mid := time.Now()
		s.main(func() { s.bar.SetPixels(buf, w, h) })
		paintSum += mid.Sub(start)
		sendSum += time.Since(mid)
	}
	s.capture(in, "G9-go-pixels", map[string]any{
		"paintMs": float64(paintSum.Microseconds()) / frames / 1000,
		"sendMs":  float64(sendSum.Microseconds()) / frames / 1000,
	})
}

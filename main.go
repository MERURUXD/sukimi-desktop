package main

import (
	"log"
	"os"
	"path/filepath"

	"github.com/MERURUXD/sukimi-desktop/internal/api"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	mygo.App.WhenReady(func() {
		dir, err := mygo.App.Path(mygo.PathUserData)
		if err != nil {
			log.Printf("找不到数据目录，设置不会保存：%v", err)
		}
		cfg := &config{}
		var store api.TokenStore = &api.MemoryTokens{}
		if dir != "" {
			cfg = loadConfig(dir)
			store = api.FileTokens{Path: filepath.Join(dir, "refresh-token")}
		}
		title := "Sukimi"
		if os.Getenv("SUKIMI_DEMO") != "" {
			url, err := startDemo()
			if err != nil {
				log.Fatalf("演示服务端起不来：%v", err)
			}
			// 演示用内存里的设置和令牌，不碰真实数据
			cfg, store, title = &config{Server: url}, &api.MemoryTokens{}, "Sukimi（演示）"
		}
		var win *mygo.Window
		a := newApp(cfg, store, func(fn func()) { win.Update(fn) })
		a.setAppearance = mygo.Theme.SetSource
		// 窗口出来前就用存下的外观，免得先闪一下系统的颜色
		a.applyAppearance()
		win = mygo.NewWindow(mygo.WindowOptions{
			Title:     title,
			Width:     1100,
			Height:    720,
			MinWidth:  640,
			MinHeight: 480,
			// 下次打开时回到上次的位置和大小
			StateKey: "main",
			Content:  ui.View(a.view),
		})
		a.start()
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

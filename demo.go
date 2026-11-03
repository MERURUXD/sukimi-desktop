package main

import (
	"net"
	"net/http"
	"time"

	"github.com/MERURUXD/sukimi-desktop/internal/api/apitest"
)

// startDemo 在本机起一个虚构的服务端，给离线演示用：不连真服务端，不读写本机令牌和设置。
// 设环境变量 SUKIMI_DEMO=1 运行开发版即可。图片尺寸和延迟按真漫画页设，用来看翻页手感。
func startDemo() (string, error) {
	fake := apitest.New("NONE")
	fake.Mangas, fake.Chapters, fake.Pages = 12, 8, 24
	fake.CheckTime = 5 * time.Second // 检查更新大约 5 秒完成
	fake.CoverWidth, fake.CoverHeight = 300, 400
	fake.PageWidth, fake.PageHeight = 1600, 2400
	fake.Delay = 150 * time.Millisecond
	fake.BadPages = map[int]bool{6: true} // 第 7 页故意坏掉，看失败提示
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	go http.Serve(ln, fake)
	return "http://" + ln.Addr().String(), nil
}

//go:build e2e

package main

import (
	"log"

	// 只在带 e2e 标签的构建里接上自动化插件，量真窗口的帧耗时用；正式构建不带。
	_ "github.com/egoist/mygo/plugins/automation"
)

// 帧日志按微秒记，才能和操作脚本的时间段对上
func init() { log.SetFlags(log.LstdFlags | log.Lmicroseconds) }

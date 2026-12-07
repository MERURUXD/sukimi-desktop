package main

import "github.com/egoist/mygo/ui"

// 过渡层：状态仍是普通字段，读它们的绑定订阅 epoch，改了状态就 touch。
// 处理器一律经 act / act1 包装（公开接口里没有「处理器执行后」的钩子）。
var epoch = ui.NewSignal(0)

func touch() { epoch.Update(func(n int) int { return n + 1 }) }

func live[T any](fn func() T) func() T { return func() T { epoch.Get(); return fn() } }

func act(fn func()) func() { return func() { fn(); touch() } }

func act1[T any](fn func(T)) func(T) { return func(v T) { fn(v); touch() } }

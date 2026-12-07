package main

// unported 是尚未迁移到 mygo 1.0 的函数的占位（internal/tools/stubui 生成调用处）。
// 全部迁完后连同本文件删掉。
func unported(name string) string { return "mygo 1.0 未迁移：" + name }

// 下面是 1.0 里没有对应物的旧类型的占位：只为让还没迁的状态字段与逻辑能编译，长条模式不工作。
type legacyListState struct {
	Key func(int) any
}

func (legacyListState) ScrollTo(int, any)   {}
func (legacyListState) Visible() (int, int) { return -1, -1 }

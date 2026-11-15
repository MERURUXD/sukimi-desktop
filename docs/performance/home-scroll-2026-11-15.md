# 首页滚动性能，2026-11-15

首页页头和「这一周」同时可见时，离屏整帧中位数从 **8.97 ms 降至 2.01 ms，减少 77.6%**。主要收益来自省掉 CPU 裁剪遮罩，GPU 绘制时间只从 1.04 ms 降至 0.95 ms。

## 原因与改动

基线为 `3aec171`，已包含 PR #12 的页头着色器淡出。真实 D3D11 路径的独立 CPU profile 指向 `gpu.Builder.clipTexture → raster.ClipMask`。旋转的迷你封面同时旋转外层圆角裁剪，滚动时遮罩位置变化，CPU 重新逐像素生成遮罩并上传纹理。

`weekStack` 的普通封面改由图片自身绘制圆角，已读蒙层也带相同圆角。隐私模糊会放大图片，继续保留原有外层裁剪。没有调整玻璃、模糊强度、封面角度、尺寸和飞入飞出动效。

尝试过缓存整个页头，以及同时缓存内部模糊和淡出图层，均没有改善，没有保留。

## 测量

Windows，D3D11 硬件设备，拒绝 WARP。窗口始终不可见。使用 `ui.NewTester`、假服务端和本地演示素材，1280×900 DIP、125% 缩放，实际缓冲为 1600×1125。没有访问真实书库。未锁 GPU 频率，也未中断用户其他程序，采用 A/B 交替减小负载漂移。

每侧五轮交替运行。每个场景先热身 8 帧，再测 40 帧，逐帧往复滚动 ±0.37 DIP。断言实际滚动、GPU 帧序号前进、timestamp 有效。全部 800 个计量帧完成，无错误。表格为每轮 p50 的中位数，括号内为五轮 p50 范围。

| 场景 | 基线整帧 ms | 改后整帧 ms | 基线 GPU ms | 改后 GPU ms |
| --- | --- | --- | --- | --- |
| 页头与周模块同时可见 | 8.97（8.69–9.07） | 2.01（2.00–2.08） | 1.041（1.032–1.044） | 0.950（0.949–0.958） |
| 页头已隐藏的模块区 | 2.71（2.69–2.78） | 1.58（1.58–1.98） | 0.715（0.706–0.718） | 0.696（0.690–0.702） |

[原始逐帧数据与汇总](home-scroll-2026-11-15.json)保留每帧实际滚动量、GPU 序号、整帧、提交和 GPU 耗时。整帧从 `Tester.Scroll` 前计时，到同步离屏渲染完成。GPU 耗时由 D3D11 timestamp query 得到。profile 单独运行，不纳入上表。

其中 `submit_ms` 是整个 `Offscreen.Render` 的墙钟时间，包括 CPU 生成绘制指令和等待 GPU 完成，不是纯 CPU 提交时间。每次计量滚动恰好生成一帧，脚本同时断言序号增量为 1。

基线 profile 中 `raster.ClipMask` 累计 5.54 CPU 秒，占总采样 43.66%，包括初始化和 400 个 GPU 滚动帧。改后同场景 profile 中该路径没有采样。初始化仍会使用软件光栅，因此完整 profile 的软件绘制采样不能解释为 GPU 测量阶段的工作。

这些结果不包含 `Present`、DWM 合成、显示刷新、输入延迟，也不代表真实服务端或其他显卡的帧率。

## 复跑

需要已缓存的 Go 依赖与本地 `demo-data`。脚本会复制固定版本 mygo 到临时工作目录，通过临时 modfile 和 overlay 加入测试桥接，不改项目 `go.mod` 或依赖缓存。

```powershell
.\scripts\Measure-HomeGpu.ps1 -Label before
# 切到待测代码后构建另一份二进制
.\scripts\Measure-HomeGpu.ps1 -Label after
foreach ($i in 1..5) {
    .\scripts\Measure-HomeGpu.ps1 -Label "a-$i" -TestBinary .claude/work/home-gpu/bin/homegpu-before.test.exe
    .\scripts\Measure-HomeGpu.ps1 -Label "b-$i" -TestBinary .claude/work/home-gpu/bin/homegpu-after.test.exe
}
```

JSONL、日志和 GPU 截图在 `.claude/work/home-gpu/run-<label>/`。已有二进制的复跑不重建、不再复制依赖。缺演示素材会失败，不能把跳过测试当成通过。

## 画面与回归

GPU 截图中的差异集中在旋转封面的圆角抗锯齿边缘，普通图片没有额外缓存重采样。没有声称逐像素一致。新增测试检查隐私模糊、悬停看清、已读蒙层和恢复模糊时圆角不被填满、封面不溢出。既有周视图、托盘动效、隐私测试及 PR #12 的小数像素分配守卫一起运行。

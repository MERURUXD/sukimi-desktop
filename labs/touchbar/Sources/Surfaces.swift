import AppKit
import Metal
import QuartzCore

/// 以闭包绘制的定宽视图。width 为 nil 时尽量占满可用宽度。
class CanvasView: NSView {
    var width: CGFloat?
    var painter: (NSRect) -> Void
    private var widthConstraint: NSLayoutConstraint!

    init(width: CGFloat? = nil, _ painter: @escaping (NSRect) -> Void) {
        self.width = width
        self.painter = painter
        super.init(frame: NSRect(x: 0, y: 0, width: width ?? 685, height: 30))
        translatesAutoresizingMaskIntoConstraints = false
        widthConstraint = widthAnchor.constraint(equalToConstant: width ?? 2000)
        // 占满时优先级要低于 Touch Bar 自身的排版约束，否则视图保持 2000pt、超出部分被裁掉
        if width == nil { widthConstraint.priority = .init(1) }
        widthConstraint.isActive = true
    }

    required init?(coder: NSCoder) { fatalError() }

    func setWidth(_ w: CGFloat, animated: Bool) {
        if animated { widthConstraint.animator().constant = w } else { widthConstraint.constant = w }
    }

    override func draw(_ dirtyRect: NSRect) { painter(bounds) }
}

func drawText(_ s: String, at p: NSPoint, size: CGFloat = 11, color: NSColor = .white,
              weight: NSFont.Weight = .regular) {
    (s as NSString).draw(at: p, withAttributes: [
        .font: NSFont.systemFont(ofSize: size, weight: weight), .foregroundColor: color])
}

/// 材质实验用的彩色衬底：高对比色条加文字，折射、模糊与染色一眼可辨。
func paintBackdrop(_ r: NSRect, offset: CGFloat = 0) {
    let colors: [NSColor] = [.systemRed, .systemOrange, .systemYellow, .systemGreen, .systemTeal, .systemBlue, .systemPurple, .white]
    let w: CGFloat = 14
    var i = Int(floor((r.minX - offset) / w))
    while CGFloat(i) * w + offset < r.maxX {
        colors[((i % colors.count) + colors.count) % colors.count].setFill()
        NSRect(x: CGFloat(i) * w + offset, y: r.minY, width: w, height: r.height).fill()
        i += 1
    }
    for x in stride(from: offset.truncatingRemainder(dividingBy: 90) - 90, to: r.maxX, by: 90) {
        drawText("Aa 012", at: NSPoint(x: x, y: 8), size: 12, color: .black, weight: .bold)
    }
}

/// 帧节拍统计。
struct FrameMeter {
    private(set) var stamps: [CFTimeInterval] = []
    mutating func tick(_ t: CFTimeInterval) {
        stamps.append(t)
        if stamps.count > 600 { stamps.removeFirst(stamps.count - 600) }
    }
    var stats: [String: Any] {
        let gaps = zip(stamps.dropFirst(), stamps).map { ($0 - $1) * 1000 }.sorted()
        guard !gaps.isEmpty, let first = stamps.first, let last = stamps.last, last > first else { return ["frames": stamps.count] }
        func pick(_ q: Double) -> Double { (gaps[Int(Double(gaps.count - 1) * q)] * 100).rounded() / 100 }
        return ["frames": stamps.count, "fps": (Double(stamps.count - 1) / (last - first) * 10).rounded() / 10,
                "gapP50ms": pick(0.5), "gapP95ms": pick(0.95), "gapMaxms": pick(1)]
    }
}

/// 由 CADisplayLink 驱动的视图基类：离开窗口即停，避免换实验后继续跑。
class TickingView: CanvasView {
    var meter = FrameMeter()
    var onTick: ((CFTimeInterval) -> Void)?
    private var link: CADisplayLink?

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        link?.invalidate()
        link = nil
        guard window != nil else { return }
        link = displayLink(target: self, selector: #selector(tick(_:)))
        link?.add(to: .main, forMode: .common)
    }

    @objc private func tick(_ l: CADisplayLink) {
        meter.tick(l.timestamp)
        onTick?(l.targetTimestamp)
    }

    func stop() {
        link?.invalidate()
        link = nil
    }
}

/// CAMetalLayer 全自定义渲染；着色器运行时编译，不依赖 Xcode 工程或预编译的 metallib。
class MetalView: TickingView {
    private let device = MTLCreateSystemDefaultDevice()!
    private var queue: MTLCommandQueue!
    private var pipeline: MTLRenderPipelineState!
    private(set) var presented = FrameMeter()
    /// 呈现回调触发次数；与 presented 分开记，用来区分「没回调」和「回调了但没有时间」。
    private(set) var presentCallbacks = 0
    private var metalLayer: CAMetalLayer { layer as! CAMetalLayer }
    /// 传给着色器的指针位置（0…1），负值表示没有触点。
    var pointer: Float = -1

    private static let source = """
    #include <metal_stdlib>
    using namespace metal;
    struct V { float4 p [[position]]; float2 uv; };
    vertex V vs(uint i [[vertex_id]]) {
        float2 q = float2((i << 1) & 2, i & 2);
        V v; v.p = float4(q * 2 - 1, 0, 1); v.uv = q; return v;
    }
    fragment float4 fs(V v [[stage_in]], constant float3 &u [[buffer(0)]]) {
        float t = u.x, px = u.y, aspect = u.z;
        float2 p = float2(v.uv.x * aspect, v.uv.y);
        float wave = 0.5 + 0.5 * sin(p.x * 3.0 - t * 4.0 + sin(p.y * 6.0 + t));
        float3 c = 0.5 + 0.5 * cos(6.2831 * (p.x / aspect + float3(0.0, 0.33, 0.67)) + t);
        c *= 0.15 + 0.85 * wave * wave;
        if (px >= 0) { float d = length(p - float2(px * aspect, 0.5)); c += exp(-d * d * 6.0); }
        return float4(c, 1);
    }
    """

    override func makeBackingLayer() -> CALayer {
        let l = CAMetalLayer()
        l.device = device
        l.pixelFormat = .bgra8Unorm
        return l
    }

    init(width: CGFloat? = nil) {
        super.init(width: width) { _ in }
        wantsLayer = true
        queue = device.makeCommandQueue()
        do {
            let lib = try device.makeLibrary(source: Self.source, options: nil)
            let d = MTLRenderPipelineDescriptor()
            d.vertexFunction = lib.makeFunction(name: "vs")
            d.fragmentFunction = lib.makeFunction(name: "fs")
            d.colorAttachments[0].pixelFormat = .bgra8Unorm
            pipeline = try device.makeRenderPipelineState(descriptor: d)
        } catch {
            print("metal: \(error)")
        }
        onTick = { [weak self] t in self?.render(t) }
    }

    required init?(coder: NSCoder) { fatalError() }

    private func render(_ time: CFTimeInterval) {
        let scale = window?.backingScaleFactor ?? 2
        metalLayer.contentsScale = scale
        metalLayer.drawableSize = CGSize(width: bounds.width * scale, height: bounds.height * scale)
        guard bounds.width > 0, let drawable = metalLayer.nextDrawable(), let cmd = queue.makeCommandBuffer() else { return }
        let pass = MTLRenderPassDescriptor()
        pass.colorAttachments[0].texture = drawable.texture
        pass.colorAttachments[0].loadAction = .clear
        let enc = cmd.makeRenderCommandEncoder(descriptor: pass)!
        enc.setRenderPipelineState(pipeline)
        var u = SIMD3<Float>(Float(time.truncatingRemainder(dividingBy: 1000)), pointer, Float(bounds.width / bounds.height))
        enc.setFragmentBytes(&u, length: MemoryLayout<SIMD3<Float>>.size, index: 0)
        enc.drawPrimitives(type: .triangle, vertexStart: 0, vertexCount: 3)
        enc.endEncoding()
        drawable.addPresentedHandler { [weak self] d in
            let t = d.presentedTime
            DispatchQueue.main.async {
                self?.presentCallbacks += 1
                if t > 0 { self?.presented.tick(t) }
            }
        }
        cmd.present(drawable)
        cmd.commit()
    }
}

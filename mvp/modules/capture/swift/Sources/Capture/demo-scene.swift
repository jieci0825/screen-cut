import AppKit
import QuartzCore

/// 固定输入的遮挡实验。两个互不隶属的普通窗口，只有蓝色目标被选为采集源。
@MainActor final class DemoScene {
    static let duration = 12
    private let target: NSWindow
    private let cover: NSWindow
    private let clock = CATextLayer()
    private let marker = CALayer()
    private let list = CATextLayer()
    private var timer: Timer?
    private var covered = false
    var windowID: Int { target.windowNumber }
    var size: CGSize { target.frame.size }

    /// 创建带小字号样本、计时器和滚动列表的 16:9 窗口。
    init() {
        // 在 Retina 屏幕上产生 1920 × 1080 的独立源窗口。
        let screen = NSScreen.main?.visibleFrame ?? CGRect(x: 0, y: 0, width: 960, height: 540)
        let frame = CGRect(x: floor(screen.midX - 480), y: floor(screen.midY - 270), width: 960, height: 540)
        target = Self.window(frame: frame, title: "Screen Cut · 测试画面", color: .white)
        cover = Self.window(frame: frame.insetBy(dx: -8, dy: -8), title: "Screen Cut · 遮挡层", color: .magenta)

        // 静态文字用于查看录屏后边缘、细线以及中英文可读性。
        let content = NSView(frame: CGRect(origin: .zero, size: frame.size))
        content.wantsLayer = true
        target.contentView = content
        let ink = NSColor(srgbRed: 0.071, green: 0.114, blue: 0.204, alpha: 1)
        let blue = NSColor(srgbRed: 0.08, green: 0.32, blue: 0.92, alpha: 1)
        Self.label("SCREEN CUT     /     01", in: content, x: 48, y: 462, size: 16, color: blue)
        Self.label("窗口录制测试", in: content, x: 48, y: 384, size: 36, color: ink)
        Self.label("第 3–9 秒遮挡窗口，核对计时与滚动是否连续。", in: content, x: 48, y: 337, size: 16, color: ink)
        for (i, size) in [16, 14, 12, 10].enumerated() {
            Self.label("\(size) pt    清晰度测试  AaBb 0123456789  { [ ] }", in: content,
                       x: 48, y: CGFloat(253 - 38 * i), size: CGFloat(size), color: ink)
        }
        Self.label("画面应在 10.0 秒定格，12 秒自动结束。", in: content, x: 48, y: 52, size: 14, color: ink)

        // 通过固定的蓝色方块跟踪时间，便于独立解码后计算位置。
        let root = content.layer!
        let scale = target.backingScaleFactor
        clock.frame = CGRect(x: 620, y: 385, width: 310, height: 92)
        clock.contentsScale = scale
        clock.font = NSFont.monospacedDigitSystemFont(ofSize: 72, weight: .bold)
        clock.fontSize = 72
        clock.actions = ["contents": NSNull(), "string": NSNull()]
        clock.foregroundColor = blue.cgColor
        root.addSublayer(clock)
        marker.backgroundColor = blue.cgColor
        marker.frame = CGRect(x: 48, y: 20, width: 28, height: 20)
        root.addSublayer(marker)

        // 预先栅格化文本，只变更位置，减少自测窗口本身的绘制开销。
        let clip = CALayer()
        clip.frame = CGRect(x: 530, y: 88, width: 382, height: 264)
        clip.masksToBounds = true
        clip.backgroundColor = ink.cgColor
        root.addSublayer(clip)
        list.frame = CGRect(x: 20, y: -800, width: 350, height: 1120)
        list.contentsScale = scale
        list.font = NSFont.monospacedSystemFont(ofSize: 15, weight: .regular)
        list.fontSize = 15
        list.foregroundColor = NSColor.white.cgColor
        list.string = (1...58).map { String(format: "%02d   window.frame  •  %04d px", $0, $0 * 17) }
            .joined(separator: "\n")
        clip.addSublayer(list)

        // 高饱和品红色只存在于遮挡层，目标内不包含该颜色。
        Self.label("遮挡中 · 录屏应只显示下层窗口", in: cover.contentView!,
                   x: 280, y: 260, size: 26, color: .white)
        update(0)
        target.orderFrontRegardless()
        target.displayIfNeeded()
    }

    /// 创建没有标题栏和阴影的完全不透明窗口。
    private static func window(frame: CGRect, title: String, color: NSColor) -> NSWindow {
        // 两个窗口独立排序，遮挡时不隐藏或最小化目标。
        let window = NSWindow(contentRect: frame, styleMask: .borderless, backing: .buffered, defer: false)
        window.title = title
        window.animationBehavior = .none
        window.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        window.isReleasedWhenClosed = false
        window.backgroundColor = color
        window.isOpaque = true
        window.hasShadow = false
        return window
    }

    /// 布局静态样本文本。
    private static func label(_ text: String, in parent: NSView, x: CGFloat, y: CGFloat, size: CGFloat, color: NSColor) {
        // 使用系统字体以复现日常屏幕的小字渲染。
        let label = NSTextField(labelWithString: text)
        label.font = .systemFont(ofSize: size, weight: size >= 16 ? .semibold : .regular)
        label.textColor = color
        label.sizeToFit()
        label.setFrameOrigin(CGPoint(x: x, y: y))
        parent.addSubview(label)
    }

    /// 用单调时钟驱动画面，最后两秒停止绘制，检验静止尾帧。
    func run() {
        // 定时器独立于窗口可见性，避免遮挡后主动暂停动画。
        let start = CACurrentMediaTime()
        let timer = Timer(timeInterval: 1.0 / 60, repeats: true) { [weak self] timer in
            let elapsed = CACurrentMediaTime() - start
            MainActor.assumeIsolated { self?.update(min(10, elapsed)) }
            if elapsed >= 10 { timer.invalidate() }
        }
        self.timer = timer
        RunLoop.main.add(timer, forMode: .common)
    }

    /// 同步时间、位置与遮挡阶段。
    private func update(_ seconds: Double) {
        // 第 3 秒完全覆盖目标，第 9 秒移除遮挡。
        let hide = seconds >= 3 && seconds < 9
        if hide != covered {
            covered = hide
            if hide {
                cover.orderFrontRegardless()
            } else {
                cover.orderOut(nil)
            }
        }

        // 禁用隐式动画，让每一帧的运动位置与源时钟直接对应。
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        let value = String(format: "%05.2f s", seconds)
        clock.string = value
        marker.frame.origin.x = 48 + 836 * seconds / 10
        list.frame.origin.y = -800 + 80 * seconds
        clock.displayIfNeeded()
        CATransaction.commit()
        CATransaction.flush()
    }

    /// 手动或自动停止时关闭两个样本窗口。
    func close() {
        // 防止测试窗口和定时器延续到下一次录制。
        timer?.invalidate()
        cover.close()
        target.close()
    }
}

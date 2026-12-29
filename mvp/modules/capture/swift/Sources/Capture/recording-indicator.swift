import AppKit
import QuartzCore

/// 在显示器右上角提供可拖动的录屏时间和停止按钮。
@MainActor final class RecordingIndicator: NSObject {
    private let panel: NSPanel
    private var timer: Timer?
    private let stop: () -> Void

    /// 非激活面板不抢目标应用焦点，单窗口过滤器和全屏排除规则都不会录下它。
    init(stop: @escaping () -> Void) {
        self.stop = stop
        let area = NSScreen.main?.visibleFrame ?? .zero
        let frame = CGRect(x: area.maxX - 160, y: area.maxY - 58, width: 142, height: 42)
        panel = NSPanel(contentRect: frame, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        super.init()

        // 保持独立于控制台，切换到其他应用时仍能结束录制。
        panel.level = .floating
        panel.hidesOnDeactivate = false
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        panel.isMovableByWindowBackground = true
        panel.isReleasedWhenClosed = false
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.hasShadow = true
        guard let view = panel.contentView else { return }
        view.wantsLayer = true
        view.layer?.backgroundColor = NSColor(srgbRed: 0.10, green: 0.12, blue: 0.18, alpha: 0.96).cgColor
        view.layer?.cornerRadius = 8

        // 保留可见的录制动画，降低桌面完全静止时系统合成器降频的影响。
        let ring = CAShapeLayer()
        ring.frame = CGRect(x: 13, y: 13, width: 16, height: 16)
        ring.path = CGPath(ellipseIn: ring.bounds.insetBy(dx: 1, dy: 1), transform: nil)
        ring.fillColor = nil
        ring.strokeColor = NSColor.systemRed.cgColor
        ring.lineWidth = 3
        ring.strokeEnd = 0.76
        ring.lineCap = .round
        view.layer?.addSublayer(ring)
        let turn = CABasicAnimation(keyPath: "transform.rotation")
        turn.fromValue = 0
        turn.toValue = 2 * Double.pi
        turn.duration = 1.8
        turn.repeatCount = .infinity
        ring.add(turn, forKey: "rotate")

        // 计时仅用于展示，编码和真实时长仍使用采集时钟。
        let clock = NSTextField(labelWithString: "00:00")
        clock.frame = CGRect(x: 36, y: 11, width: 65, height: 20)
        clock.font = .monospacedDigitSystemFont(ofSize: 15, weight: .medium)
        clock.textColor = .white
        view.addSubview(clock)
        let start = CACurrentMediaTime()
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { _ in
            let seconds = Int(CACurrentMediaTime() - start)
            MainActor.assumeIsolated {
                clock.stringValue = String(format: "%02d:%02d", seconds / 60, seconds % 60)
            }
        }

        // 点击方形按钮保存，不需要切回录屏控制台。
        let button = NSButton(title: "", target: self, action: #selector(stopRecording))
        button.frame = CGRect(x: 99, y: 5, width: 34, height: 32)
        button.image = NSImage(systemSymbolName: "stop.fill", accessibilityDescription: "停止并保存录屏")
        button.isBordered = false
        button.contentTintColor = .white
        button.toolTip = "停止并保存"
        view.addSubview(button)
        panel.orderFrontRegardless()
    }

    /// 将停止操作交回录制器。
    @objc private func stopRecording() {
        // 与控制台共用封装逻辑。
        stop()
    }

    /// 移除录制指示器并停止更新计时。
    func remove() {
        // 取消定时器对标签的持有。
        timer?.invalidate()
        panel.close()
    }
}

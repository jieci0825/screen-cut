import AppKit

/// 在指定显示器上拖出选区。按 Esc、右键或切换应用均可取消。
@MainActor final class RegionPicker: NSPanel {
    private let overlay = SelectionView()
    private var response: CheckedContinuation<Region, Never>?
    override var canBecomeKey: Bool { true }

    /// 构造覆盖整个显示器的透明面板。
    init(screen: NSScreen) {
        // 屏幕坐标使用 AppKit 的全局框架，选区坐标只在面板内计算。
        super.init(contentRect: screen.frame, styleMask: .borderless, backing: .buffered, defer: false)
        setFrame(screen.frame, display: false)
        backgroundColor = .clear
        isOpaque = false
        hasShadow = false
        level = .screenSaver
        collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary]
        contentView = overlay
        overlay.finished = { [weak self] selection in self?.complete(selection) }
    }

    /// 暂时隐藏控制台，等用户完成选择后恢复。
    func pick() async -> Region {
        // 避免录屏控制台挡住希望选择的区域。
        let controls = NSApp.keyWindow
        controls?.orderOut(nil)
        defer { controls?.makeKeyAndOrderFront(nil) }
        return await withCheckedContinuation { continuation in
            response = continuation
            makeKeyAndOrderFront(nil)
            makeFirstResponder(overlay)
        }
    }

    /// 切换焦点后取消选择，避免透明面板遮住其他应用。
    override func resignKey() {
        // 正常结束已清空回调，不会重复返回结果。
        super.resignKey()
        complete(.zero)
    }

    /// 只消费一次选择结果并关闭面板。
    private func complete(_ rect: CGRect) {
        // 视图使用左上角为原点的坐标，与采集端保持一致。
        guard let response else { return }
        self.response = nil
        orderOut(nil)
        response.resume(returning: Region(
            x: Int(rect.minX), y: Int(rect.minY), width: Int(rect.width), height: Int(rect.height)
        ))
    }
}

/// 绘制镂空遮罩和实时像素尺寸。
@MainActor private final class SelectionView: NSView {
    var finished: ((CGRect) -> Void)?
    private var origin: CGPoint?
    private var selection = CGRect.zero
    override var acceptsFirstResponder: Bool { true }
    override var isFlipped: Bool { true }

    /// 拖拽时使用十字光标。
    override func resetCursorRects() {
        // 整个面板都支持框选。
        addCursorRect(bounds, cursor: .crosshair)
    }

    /// 记录拖拽起点。
    override func mouseDown(with event: NSEvent) {
        // 每次拖拽从一个新的空选区开始。
        origin = convert(event.locationInWindow, from: nil)
        selection = .zero
        needsDisplay = true
    }

    /// 允许往任意方向拖出选区，并限定在所选屏幕内。
    override func mouseDragged(with event: NSEvent) {
        // 把鼠标位置映射到左上角原点，向外取整到完整逻辑点。
        guard let origin else { return }
        let p = convert(event.locationInWindow, from: nil)
        selection = CGRect(
            x: min(origin.x, p.x), y: min(origin.y, p.y),
            width: abs(p.x - origin.x), height: abs(p.y - origin.y)
        ).integral.intersection(bounds)
        needsDisplay = true
    }

    /// 松开鼠标时提交有效矩形，误点时允许重新选择。
    override func mouseUp(with event: NSEvent) {
        // 避免生成无法编码的极小视频。
        mouseDragged(with: event)
        origin = nil
        if selection.width >= 32, selection.height >= 32 {
            finished?(selection)
        } else {
            selection = .zero
            needsDisplay = true
        }
    }

    /// 右键放弃本次更改。
    override func rightMouseDown(with event: NSEvent) {
        // 空矩形表示取消。
        finished?(.zero)
    }

    /// 允许通过 Esc 退出覆盖层。
    override func keyDown(with event: NSEvent) {
        // 其余键不影响选择。
        if event.keyCode == 53 { finished?(.zero) }
    }

    /// 选区内保持透明，边缘显示实际像素数。
    override func draw(_ dirtyRect: NSRect) {
        // 使用 copy 覆盖旧蒙版，防止多次拖动造成阴影累积。
        NSColor.black.withAlphaComponent(0.42).setFill()
        bounds.fill(using: .copy)
        var text = "拖动框选录制区域     Esc 取消"
        var point = CGPoint(x: bounds.midX, y: 65)
        if !selection.isEmpty {
            NSColor.clear.setFill()
            selection.fill(using: .copy)
            NSColor.white.setStroke()
            NSBezierPath(rect: selection).stroke()
            let scale = window?.backingScaleFactor ?? 1
            text = "\(Int(selection.width * scale)) × \(Int(selection.height * scale))"
            point = CGPoint(x: selection.midX, y: max(22, selection.minY - 24))
        }

        // 提示框始终在屏幕范围内。
        let label = NSAttributedString(string: text, attributes: [
            .foregroundColor: NSColor.white,
            .font: NSFont.monospacedDigitSystemFont(ofSize: 14, weight: .medium)
        ])
        let size = label.size()
        let x = max(18, min(point.x - size.width / 2, bounds.width - size.width - 18))
        let rect = CGRect(x: x, y: point.y - size.height / 2, width: size.width, height: size.height)
        NSColor.black.withAlphaComponent(0.8).setFill()
        NSBezierPath(roundedRect: rect.insetBy(dx: -12, dy: -8), xRadius: 6, yRadius: 6).fill()
        label.draw(in: rect)
    }
}

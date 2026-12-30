import AppKit
import CoreImage
import ScreenCaptureKit

/// 只在本次录制需要鼠标效果时读取点击位置和系统指针，不修改桌面光标。
@MainActor final class PointerDisplay {
    private let target: InputTarget
    private let writer: VideoWriter
    private let output: CGSize
    private let zoom: CGFloat
    private let interval: Double
    private let drawsClicks: Bool
    private var monitor: Any?
    private var timer: DispatchSourceTimer?
    private var lastPosition: CGPoint?
    private var lastSize = CGSize.zero
    private var lastHotSpot = CGPoint.zero

    /// 使用最终编码尺寸，选区和副屏均从各自的桌面原点换算。
    init?(target: InputTarget, writer: VideoWriter, request: Request, configuration: SCStreamConfiguration) {
        // 隐藏光标或沿用无点击效果的系统原指针时不安装监听。
        guard request.drawsPointer || request.drawsClicks else { return nil }
        self.target = target
        self.writer = writer
        output = CGSize(width: configuration.width, height: configuration.height)
        zoom = CGFloat(request.effects.pointerSize) / 100
        interval = configuration.minimumFrameInterval.seconds
        drawsClicks = request.drawsClicks
    }

    /// 点击取按下时的位置，放大指针按录制帧率跟踪移动。
    func start() throws {
        // 只订阅鼠标按下，不要求用户为点击动画开启键盘输入监控。
        if drawsClicks {
            monitor = NSEvent.addGlobalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown, .otherMouseDown]) {
                [weak self] event in
                guard let self, let point = event.cgEvent?.location, let hit = self.location(point) else { return }
                self.writer.showClick(at: hit.point)
            }
            guard monitor != nil else { throw recordingError("无法监听鼠标点击，请关闭点击效果后重试。") }
        }

        // 系统指针已从采集流隐藏，画面静止时仍要能跟随鼠标。
        guard zoom > 1 else { return }
        refreshPointer()
        let timer = DispatchSource.makeTimerSource(queue: .main)
        timer.schedule(deadline: .now() + interval, repeating: interval)
        timer.setEventHandler { [weak self] in self?.refreshPointer() }
        timer.resume()
        self.timer = timer
    }

    /// 暂停、停止和启动失败时立即撤销本次监听。
    func stop() {
        // 恢复时重新取得指针，即使暂停前后它位于同一位置。
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        timer?.cancel()
        timer = nil
        lastPosition = nil
    }

    /// 将桌面左上角坐标映射到 Core Image 的左下角坐标，排除窗口上方的遮挡物。
    private func location(_ point: CGPoint) -> (point: CGPoint, scale: CGFloat)? {
        // 窗口可能在录制中移动或缩放，命中窗口和所属进程都必须与原目标一致。
        let frame: CGRect
        switch target {
        case .area(let area):
            frame = area
        case .window(let pid, let id):
            let screenPoint = CGPoint(x: point.x, y: CGDisplayBounds(CGMainDisplayID()).height - point.y)
            guard NSWindow.windowNumber(at: screenPoint, belowWindowWithWindowNumber: 0) == Int(id),
                  let windows = CGWindowListCopyWindowInfo(.optionIncludingWindow, id) as? [[String: Any]],
                  let window = windows.first, window[kCGWindowOwnerPID as String] as? pid_t == pid,
                  let bounds = window[kCGWindowBounds as String] as? [String: Any],
                  let rect = CGRect(dictionaryRepresentation: bounds as CFDictionary) else { return nil }
            frame = rect
        }

        // 缩放保留宽高比，使用画布中心对齐实际内容，包含窗口变形后的留白。
        guard frame.contains(point), frame.width > 0, frame.height > 0 else { return nil }
        let scale = min(output.width / frame.width, output.height / frame.height)
        let x = output.width / 2 + (point.x - frame.midX) * scale
        let y = output.height / 2 - (point.y - frame.midY) * scale
        return (CGPoint(x: round(x), y: round(y)), scale)
    }

    /// 围绕实际点击热点缩放指针图像，跨越录制边界时清除旧图层。
    private func refreshPointer() {
        // 系统未提供当前形状时使用标准箭头，窗口被遮挡时不叠加其他应用的指针。
        guard let point = CGEvent(source: nil)?.location, let hit = location(point) else {
            if lastPosition != nil { writer.showPointer(nil) }
            lastPosition = nil
            return
        }
        let cursor = NSCursor.currentSystem ?? NSCursor.arrow
        let size = cursor.image.size
        let scale = hit.scale * zoom
        let extent = CGSize(width: size.width * scale, height: size.height * scale)
        guard lastPosition != hit.point || lastSize != extent || lastHotSpot != cursor.hotSpot else { return }

        // 热点以图像左上角为原点，图层则从左下角放置。
        guard let bitmap = cursor.image.cgImage(forProposedRect: nil, context: nil, hints: nil) else { return }
        let transform = CGAffineTransform(
            translationX: hit.point.x - cursor.hotSpot.x * scale,
            y: hit.point.y - (size.height - cursor.hotSpot.y) * scale
        ).scaledBy(x: extent.width / CGFloat(bitmap.width), y: extent.height / CGFloat(bitmap.height))
        writer.showPointer(CIImage(cgImage: bitmap).transformed(by: transform))
        lastPosition = hit.point
        lastSize = extent
        lastHotSpot = cursor.hotSpot
    }
}

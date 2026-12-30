import CoreImage
import CoreVideo

/// 在写入队列一次性合成点击提示、放大的指针和键帽，始终保留干净的源帧。
final class InputOverlay {
    let keys: KeyOverlay?
    var pointer: CIImage? {
        didSet { dirty = true }
    }
    var click: (point: CGPoint, time: Double)?

    private lazy var context = CIContext(options: [
        .cacheIntermediates: false,
        .workingColorSpace: NSNull()
    ])
    private let ripple: Bool
    private let mark: CIImage?
    private var dirty = false

    /// 只为本次实际开启的效果分配绘制资源。
    init?(request: Request, width: Int, height: Int) {
        // 默认录制不经过图层合成。
        guard request.needsOverlay else { return nil }
        keys = request.showKeys ? KeyOverlay(width: width, height: height, effects: request.effects) : nil
        ripple = request.effects.clickEffect == "ripple"
        mark = request.drawsClicks ? Self.clickMark(ripple: ripple) : nil
    }

    /// 暂停时丢弃所有输入提示，恢复后不重播旧点击或按键。
    func clear() {
        // 标记底图需要刷新，避免静止画面保留暂停前的图层。
        pointer = nil
        click = nil
        keys?.update([], at: 0)
    }

    /// 只有图层变化或动画尚未结束时才需要在静止画面上补帧。
    func needsFrame(at time: Double) -> Bool {
        // 动画结束后还会提交一次没有该图层的画面。
        dirty || click != nil || keys?.needsFrame(at: time) == true
    }

    /// 点击纹理只绘制一次，动画按视频时钟调整位置、尺寸和透明度。
    private static func clickMark(ripple: Bool) -> CIImage? {
        // 留出抗锯齿边界，环形波纹中间保持透明。
        guard let canvas = CGContext(
            data: nil, width: 128, height: 128, bitsPerComponent: 8, bytesPerRow: 0,
            space: CGColorSpaceCreateDeviceRGB(),
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ) else { return nil }
        canvas.clear(CGRect(x: 0, y: 0, width: 128, height: 128))
        let circle = CGRect(x: 6, y: 6, width: 116, height: 116)
        if ripple {
            canvas.setStrokeColor(red: 0.78, green: 0.92, blue: 1, alpha: 1)
            canvas.setLineWidth(6)
            canvas.strokeEllipse(in: circle)
        } else {
            canvas.setFillColor(red: 1, green: 0.91, blue: 0.44, alpha: 0.65)
            canvas.fillEllipse(in: circle)
        }
        guard let image = canvas.makeImage() else { return nil }
        return CIImage(cgImage: image)
    }

    /// 波纹扩散 560 毫秒，高亮停留 300 毫秒后在 200 毫秒内淡出。
    private func clickImage(at time: Double, height: CGFloat) -> CIImage? {
        // 点击位置在按下时固定，拖动鼠标不会带走动画。
        guard let click else { return nil }
        let age = time - click.time
        guard let mark, age < (ripple ? 0.56 : 0.50) else {
            self.click = nil
            return nil
        }
        guard age >= 0 else { return nil }

        // 维持与预览相同的扩散倍数，小选区保留清晰的最小半径。
        let progress = CGFloat(ripple ? age / 0.56 : max(0, (age - 0.30) / 0.20))
        let remaining = 1 - progress
        let zoom = ripple ? 1.5 - 1.2 * remaining * remaining * remaining : 1
        let radius = min(48, max(12, height * 0.02)) * zoom
        let scale = radius / 58
        let transform = CGAffineTransform(translationX: click.point.x, y: click.point.y)
            .scaledBy(x: scale, y: scale)
            .translatedBy(x: -64, y: -64)
        return mark.transformed(by: transform).applyingFilter("CIColorMatrix", parameters: [
            "inputAVector": CIVector(x: 0, y: 0, z: 0, w: remaining)
        ])
    }

    /// 将可见图层放到独立的编码缓冲区，没有图层时直接返回源帧。
    func render(_ image: CVPixelBuffer, at time: Double, pool: CVPixelBufferPool?) throws -> CVPixelBuffer {
        // 指针绘制在点击标记之上，键帽最后绘制。
        let mark = clickImage(at: time, height: CGFloat(CVPixelBufferGetHeight(image)))
        let caps = keys?.image(at: time)
        dirty = false
        guard mark != nil || pointer != nil || caps != nil else { return image }
        var output: CVPixelBuffer?
        guard let pool, CVPixelBufferPoolCreatePixelBuffer(nil, pool, &output) == kCVReturnSuccess,
              let output else {
            dirty = true
            throw recordingError("无法分配鼠标与按键画面缓冲区。")
        }

        // 指针或波纹可能超出边缘，输出范围始终以采集帧为准。
        let base = CIImage(cvPixelBuffer: image)
        var result = base
        if let mark { result = mark.composited(over: result) }
        if let pointer { result = pointer.composited(over: result) }
        if let caps { result = caps.composited(over: result) }
        context.render(result, to: output, bounds: base.extent, colorSpace: nil)
        return output
    }
}

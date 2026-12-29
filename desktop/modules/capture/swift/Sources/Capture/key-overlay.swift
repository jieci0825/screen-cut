import AppKit
import CoreImage
import CoreText

/// 只在写入队列上维护当前一组键帽。原始画面不变，静止时也能移除提示。
final class KeyOverlay {
    private let width: CGFloat
    private let height: CGFloat
    private let context = CIContext(options: [
        .cacheIntermediates: false,
        .workingColorSpace: NSNull()
    ])
    private var labels: [String] = []
    private var count = 1
    private var layer: CIImage?
    private var releasedAt: Double?
    private var lastOpacity: CGFloat = 0

    /// 键帽在固定的编码画布内定位，跟随输出分辨率缩放。
    init(width: Int, height: Int) {
        // Core Image 使用左下角为原点的像素坐标。
        self.width = CGFloat(width)
        self.height = CGFloat(height)
    }

    /// nil 表示松开，空数组表示立即清空，其他值表示新的按键组合。
    func update(_ keys: [String]?, at time: Double) {
        // 短按松开后保留原来的组合，长按期间不淡出。
        guard let keys else {
            if layer != nil && releasedAt == nil { releasedAt = time }
            return
        }
        guard !keys.isEmpty else {
            labels = []
            layer = nil
            releasedAt = nil
            return
        }

        // 重复敲击同一组合时只更新次数，文字只在组合变化时绘制。
        count = labels == keys && opacity(at: time) > 0 ? count + 1 : 1
        labels = keys
        releasedAt = nil
        layer = draw(count == 1 ? keys : keys + ["×\(count)"])
        lastOpacity = -1
    }

    /// 静止画面只在提示变化和淡出期间需要补帧。
    func needsFrame(at time: Double) -> Bool {
        // 透明度降至零时也要交一张干净的画面。
        lastOpacity != opacity(at: time)
    }

    /// 松开后停留一秒，再用 200 毫秒淡出。
    private func opacity(at time: Double) -> CGFloat {
        // 按住时保持不透明。
        guard layer != nil else { return 0 }
        guard let releasedAt else { return 1 }
        return CGFloat(min(1, max(0, (releasedAt + 1.2 - time) / 0.2)))
    }

    /// 在写入器提供的独立缓冲区内合成，不修改系统复用的采集帧。
    func render(_ image: CVPixelBuffer, at time: Double, pool: CVPixelBufferPool?) throws -> CVPixelBuffer {
        // 无提示时直接提交原始帧，并释放已消失的按键内容。
        let alpha = opacity(at: time)
        guard let layer, alpha > 0 else {
            self.layer = nil
            labels = []
            lastOpacity = 0
            return image
        }
        var output: CVPixelBuffer?
        guard let pool, CVPixelBufferPoolCreatePixelBuffer(nil, pool, &output) == kCVReturnSuccess,
              let output else { throw recordingError("无法分配按键画面缓冲区。") }

        // 只对键帽调整透明度，保留底图尺寸和颜色。
        let overlay = alpha == 1 ? layer : layer.applyingFilter("CIColorMatrix", parameters: [
            "inputAVector": CIVector(x: 0, y: 0, z: 0, w: alpha)
        ])
        let base = CIImage(cvPixelBuffer: image)
        context.render(overlay.composited(over: base), to: output, bounds: base.extent, colorSpace: nil)
        lastOpacity = alpha
        return output
    }

    /// 以实际字宽排列深色半透明键帽，过宽的组合等比缩小。
    private func draw(_ keys: [String]) -> CIImage? {
        // Core Text 可在录制队列使用，无需创建桌面浮窗。
        let size = min(64, max(14, height * 0.03))
        let font = NSFont.systemFont(ofSize: size, weight: .semibold)
        let attributes: [NSAttributedString.Key: Any] = [
            .font: font,
            .foregroundColor: NSColor.white
        ]
        let lines = keys.map { CTLineCreateWithAttributedString(NSAttributedString(string: $0, attributes: attributes)) }
        let widths = lines.map { CGFloat(CTLineGetTypographicBounds($0, nil, nil, nil)) }
        let capHeight = ceil(size * 1.75)
        let gap = ceil(size * 0.22)
        let sizes = widths.map { max(capHeight, ceil($0 + size)) }
        let total = sizes.reduce(0, +) + CGFloat(lines.count - 1) * gap
        guard let canvas = CGContext(
            data: nil,
            width: Int(total),
            height: Int(capHeight),
            bitsPerComponent: 8,
            bytesPerRow: 0,
            space: CGColorSpaceCreateDeviceRGB(),
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue
        ) else { return nil }

        // 间隔和圆角保持透明，每个键单独居中，使用相同的文字基线。
        canvas.clear(CGRect(x: 0, y: 0, width: total, height: capHeight))
        var x: CGFloat = 0
        let radius = size * 0.28
        for i in lines.indices {
            let rect = CGRect(x: x, y: 0, width: sizes[i], height: capHeight)
            canvas.setFillColor(gray: 0.09, alpha: 0.82)
            canvas.addPath(CGPath(roundedRect: rect, cornerWidth: radius, cornerHeight: radius, transform: nil))
            canvas.fillPath()
            canvas.textPosition = CGPoint(
                x: rect.midX - widths[i] / 2,
                y: round(rect.midY - (font.ascender + font.descender) / 2)
            )
            CTLineDraw(lines[i], canvas)
            x += sizes[i] + gap
        }
        guard let bitmap = canvas.makeImage() else { return nil }

        // 固定在画面左下角，组合键和连按次数从左向右展开。
        let inset = floor(width * 0.04)
        let scale = min(1, (width - 2 * inset) / total, height * 0.22 / capHeight)
        let position = CGAffineTransform(translationX: inset, y: round(height * 0.065))
        return CIImage(cgImage: bitmap).transformed(by: position.scaledBy(x: scale, y: scale))
    }
}

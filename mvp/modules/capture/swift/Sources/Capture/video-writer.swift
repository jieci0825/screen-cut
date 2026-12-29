import AVFoundation
import ScreenCaptureKit
import VideoToolbox

/// 从采集队列直接提交原生像素缓冲区，仅将统计信息交给界面。
final class VideoWriter: NSObject, SCStreamOutput, SCStreamDelegate {
    let queue = DispatchQueue(label: "app.screencut.frames", qos: .userInitiated)
    var interrupted: ((String) -> Void)?

    private let writer: AVAssetWriter
    private let input: AVAssetWriterInput
    private let adaptor: AVAssetWriterInputPixelBufferAdaptor
    private let interval: CMTime
    private var firstTime: CMTime?
    private var lastTime = CMTime.invalid
    private var lastImage: CVPixelBuffer?
    private var report: Report
    private var accepting = true

    /// 按输出分辨率和帧率设置码率预算，并要求 VideoToolbox 使用硬件编码。
    init(url: URL, width: Int, height: Int, options: Options) throws {
        // 30 帧作为预算基准，60 帧时相邻画面的冗余更多。
        let hevc = options.codec == "hevc"
        let bitsPerPixel = hevc ? 0.022 : 0.044
        let rate = Double(width * height) * 30 * bitsPerPixel * sqrt(Double(options.frameRate) / 30)
        let settings: [String: Any] = [
            AVVideoCodecKey: hevc ? AVVideoCodecType.hevc : AVVideoCodecType.h264,
            AVVideoWidthKey: width,
            AVVideoHeightKey: height,
            AVVideoEncoderSpecificationKey: [
                kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder as String: true
            ],
            AVVideoCompressionPropertiesKey: [
                AVVideoAverageBitRateKey: max(350_000, Int(rate)),
                AVVideoExpectedSourceFrameRateKey: options.frameRate,
                AVVideoMaxKeyFrameIntervalDurationKey: 2.0,
                AVVideoAllowFrameReorderingKey: false
            ],
            AVVideoColorPropertiesKey: [
                AVVideoColorPrimariesKey: AVVideoColorPrimaries_ITU_R_709_2,
                AVVideoTransferFunctionKey: AVVideoTransferFunction_ITU_R_709_2,
                AVVideoYCbCrMatrixKey: AVVideoYCbCrMatrix_ITU_R_709_2
            ]
        ]

        // MP4 只包含视频轨，沿用采集端的 NV12 像素格式。
        writer = try AVAssetWriter(outputURL: url, fileType: .mp4)
        guard writer.canApply(outputSettings: settings, forMediaType: .video) else {
            throw recordingError("当前设备不支持这组视频参数，请切换编码或缩小录制区域。")
        }
        input = AVAssetWriterInput(mediaType: .video, outputSettings: settings)
        input.expectsMediaDataInRealTime = true
        adaptor = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: nil)
        interval = CMTime(value: 1, timescale: CMTimeScale(options.frameRate))
        report = Report(
            active: true, file: url.path, width: width, height: height,
            seconds: 0, bytes: 0, frames: 0, dropped: 0, warning: ""
        )
        super.init()

        // 第一帧的采集时间对应媒体时间零点。
        guard writer.canAdd(input) else { throw recordingError("无法创建视频轨道。") }
        writer.add(input)
        guard writer.startWriting() else { throw writer.error ?? recordingError("无法创建 MP4 文件。") }
        writer.startSession(atSourceTime: .zero)
    }

    /// 按实际时间戳写入完整画面，静止时保留帧间隔。
    func stream(_ stream: SCStream, didOutputSampleBuffer sample: CMSampleBuffer, of type: SCStreamOutputType) {
        // 空闲、暂停等通知不包含可编码的新画面。
        guard accepting, type == .screen, sample.isValid,
              let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: false)
                as? [[SCStreamFrameInfo: Any]],
              let status = attachments.first?[.status] as? Int, status == SCFrameStatus.complete.rawValue,
              let image = sample.imageBuffer, sample.presentationTimeStamp.isNumeric else { return }

        // 写入失败要主动停止采集，背压时只跳过这一帧。
        if writer.status == .failed {
            accepting = false
            interrupted?(writer.error?.localizedDescription ?? "编码失败")
            return
        }
        guard input.isReadyForMoreMediaData else {
            report.dropped += 1
            return
        }

        // 保留首帧时间和最后一张图，便于补齐静止结尾。
        let start = firstTime ?? sample.presentationTimeStamp
        let pts = sample.presentationTimeStamp - start
        guard !lastTime.isValid || pts > lastTime else { return }
        guard adaptor.append(image, withPresentationTime: pts) else {
            accepting = false
            interrupted?(writer.error?.localizedDescription ?? "无法写入视频帧")
            return
        }
        firstTime = start
        lastTime = pts
        lastImage = image
        report.frames += 1
    }

    /// 系统停止共享或窗口关闭时，通知控制器保存已有画面。
    func stream(_ stream: SCStream, didStopWithError error: Error) {
        // 已收到的有效帧仍可正常封装。
        interrupted?(error.localizedDescription)
    }

    /// 获取同一采集时钟下的录制时长和已写入字节数。
    func snapshot() -> Report {
        // 串行读取帧计数与首帧时间，不在帧回调中访问文件系统。
        var current = queue.sync { () -> Report in
            var copy = report
            if let firstTime {
                copy.seconds = max(0, (CMClockGetTime(CMClockGetHostTimeClock()) - firstTime).seconds)
            }
            return copy
        }
        let attributes = try? FileManager.default.attributesOfItem(atPath: current.file)
        current.bytes = (attributes?[.size] as? NSNumber)?.int64Value ?? 0
        return current
    }

    /// 释放启动失败时创建的空文件。
    func cancel() {
        // 只清理本次会话独有的输出。
        queue.sync { accepting = false }
        if writer.status == .writing { writer.cancelWriting() }
        try? FileManager.default.removeItem(at: writer.outputURL)
    }

    /// 等待尾帧和 MP4 索引落盘，用封装结果校正实际时长。
    func finish(at stopTime: CMTime) async throws -> Report {
        // 以停止操作的时刻结束，静止画面只额外提交一张尾帧。
        try queue.sync {
            accepting = false
            guard let firstTime, let lastImage, writer.status == .writing else {
                throw writer.error ?? recordingError("没有收到有效画面，请检查目标是否已关闭或最小化。")
            }
            let end = max(lastTime + interval, stopTime - firstTime)
            if end - interval > lastTime, input.isReadyForMoreMediaData {
                guard adaptor.append(lastImage, withPresentationTime: end - interval) else {
                    throw writer.error ?? recordingError("无法保存最后一帧。")
                }
            }
            self.lastImage = nil
            writer.endSession(atSourceTime: end)
            input.markAsFinished()
        }

        // 只有写入完成的文件才会显示播放和定位入口。
        await writer.finishWriting()
        guard writer.status == .completed else {
            throw writer.error ?? recordingError("文件未保存，请检查磁盘剩余空间。")
        }
        var final = snapshot()
        final.active = false
        let media = AVURLAsset(url: writer.outputURL)
        if let duration = try? await media.load(.duration), duration.isNumeric {
            final.seconds = duration.seconds
        }
        return final
    }
}

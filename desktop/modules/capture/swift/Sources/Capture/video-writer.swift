import AVFoundation
import ScreenCaptureKit
import VideoToolbox

/// 在一条有界采集队列上提交原生像素缓冲区，静止期间保持真实时间。
final class VideoWriter: NSObject, SCStreamOutput, SCStreamDelegate {
    let queue = DispatchQueue(label: "app.screencut.frames", qos: .userInitiated)
    private let writer: AVAssetWriter
    private let input: AVAssetWriterInput
    private let adaptor: AVAssetWriterInputPixelBufferAdaptor
    private let sessionID: String
    private let notify: @Sendable (Update) -> Void
    private let interval = CMTime(value: 1, timescale: 30)
    private var firstTime: CMTime?
    private var lastTime = CMTime.invalid
    private var lastImage: CVPixelBuffer?
    private var stats = Stats(elapsedUs: 0, frames: 0, dropped: 0, maxGapUs: 0)
    private var accepting = true
    private var timer: DispatchSourceTimer?

    /// 使用 MVP 的 HEVC 30 硬件预设和 NV12 输入。
    init(request: Request, width: Int, height: Int, notify: @escaping @Sendable (Update) -> Void) throws {
        // 限制关键帧间隔，保持采集和写入的色彩空间一致。
        sessionID = request.sessionID
        self.notify = notify
        let settings: [String: Any] = [
            AVVideoCodecKey: AVVideoCodecType.hevc,
            AVVideoWidthKey: width,
            AVVideoHeightKey: height,
            AVVideoEncoderSpecificationKey: [
                kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder as String: true
            ],
            AVVideoCompressionPropertiesKey: [
                AVVideoAverageBitRateKey: max(350_000, Int(Double(width * height) * 30 * 0.022)),
                AVVideoExpectedSourceFrameRateKey: 30,
                AVVideoMaxKeyFrameIntervalDurationKey: 2.0,
                AVVideoAllowFrameReorderingKey: false
            ],
            AVVideoColorPropertiesKey: [
                AVVideoColorPrimariesKey: AVVideoColorPrimaries_ITU_R_709_2,
                AVVideoTransferFunctionKey: AVVideoTransferFunction_ITU_R_709_2,
                AVVideoYCbCrMatrixKey: AVVideoYCbCrMatrix_ITU_R_709_2
            ]
        ]

        // 第一张实际提交的画面是媒体零点。
        writer = try AVAssetWriter(outputURL: URL(fileURLWithPath: request.path), fileType: .mp4)
        guard writer.canApply(outputSettings: settings, forMediaType: .video) else {
            throw recordingError("设备无法使用当前 HEVC 编码尺寸，请缩小窗口。")
        }
        input = AVAssetWriterInput(mediaType: .video, outputSettings: settings)
        input.expectsMediaDataInRealTime = true
        adaptor = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: nil)
        super.init()
        guard writer.canAdd(input) else { throw recordingError("无法创建视频轨。") }
        writer.add(input)
        guard writer.startWriting() else { throw writer.error ?? recordingError("无法创建 MP4 文件。") }
        writer.startSession(atSourceTime: .zero)
    }

    /// 只接收完整画面，编码背压时丢弃超额帧并计数。
    func stream(_ stream: SCStream, didOutputSampleBuffer sample: CMSampleBuffer, of type: SCStreamOutputType) {
        // 系统空闲消息不包含新画面。
        guard accepting, type == .screen, sample.isValid,
              let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: false)
                  as? [[SCStreamFrameInfo: Any]],
              let status = attachments.first?[.status] as? Int, status == SCFrameStatus.complete.rawValue,
              let image = sample.imageBuffer, sample.presentationTimeStamp.isNumeric else { return }
        guard writer.status == .writing else {
            report(writer.error?.localizedDescription ?? "视频编码中断")
            return
        }
        guard input.isReadyForMoreMediaData else {
            stats.dropped += 1
            return
        }

        // 仅首帧成功后启动统计时钟，关键通知立即发送。
        let start = firstTime ?? sample.presentationTimeStamp
        let pts = sample.presentationTimeStamp - start
        guard !lastTime.isValid || pts > lastTime else { return }
        guard adaptor.append(image, withPresentationTime: pts) else {
            report(writer.error?.localizedDescription ?? "无法写入视频帧")
            return
        }
        stats.frames += 1
        if lastTime.isValid {
            stats.maxGapUs = max(stats.maxGapUs, Int64((pts - lastTime).seconds * 1_000_000))
        }
        lastTime = pts
        lastImage = image
        if firstTime == nil {
            firstTime = start
            report()
            let clock = DispatchSource.makeTimerSource(queue: queue)
            clock.schedule(deadline: .now() + .milliseconds(400), repeating: .milliseconds(400))
            clock.setEventHandler { [weak self] in self?.report() }
            clock.resume()
            timer = clock
        }
    }

    /// 系统停止共享时只报告事实，由 Go 统一发出停止命令。
    func stream(_ stream: SCStream, didStopWithError error: Error) {
        // 中断通知与画面按同一队列排序。
        queue.async { [weak self] in self?.report(error.localizedDescription) }
    }

    /// 用与帧时间戳相同的主机时钟发送进度。
    private func report(_ reason: String = "") {
        // 写入器在静止画面期间失败也要结束录制。
        guard accepting else { return }
        let warning = writer.status == .failed ? writer.error?.localizedDescription ?? "编码失败" : reason
        if !warning.isEmpty { accepting = false }
        if let firstTime {
            let elapsed = CMClockGetTime(CMClockGetHostTimeClock()) - firstTime
            stats.elapsedUs = max(0, Int64(elapsed.seconds * 1_000_000))
        }
        notify(Update(sessionID: sessionID, stats: stats, interruption: warning))
    }

    /// 释放未启动成功的采集资源。
    func cancel() {
        // 关闭定时器后再终止空写入器。
        queue.sync {
            accepting = false
            timer?.cancel()
            if writer.status == .writing { writer.cancelWriting() }
        }
    }

    /// 等待最后一帧和 MP4 索引写完，不在主线程等待采集队列。
    func finish(at stopTime: CMTime) async throws -> Stats {
        // 停止时用最后一张画面覆盖静止区间，尾帧不计入有效更新数。
        try queue.sync {
            accepting = false
            timer?.cancel()
            guard let firstTime, let lastImage, writer.status == .writing else {
                if writer.status == .writing { writer.cancelWriting() }
                throw writer.error ?? recordingError("未收到有效画面，请确认目标窗口未最小化。")
            }
            let end = max(lastTime + interval, stopTime - firstTime)
            if end - interval > lastTime, input.isReadyForMoreMediaData {
                guard adaptor.append(lastImage, withPresentationTime: end - interval) else {
                    throw writer.error ?? recordingError("无法保存最后一帧。")
                }
            }
            self.lastImage = nil
            stats.elapsedUs = Int64(end.seconds * 1_000_000)
            writer.endSession(atSourceTime: end)
            input.markAsFinished()
        }

        // 只有成功封装后才允许宿主检查临时文件。
        await writer.finishWriting()
        guard writer.status == .completed else {
            throw writer.error ?? recordingError("文件未保存，请检查磁盘剩余空间。")
        }
        return stats
    }
}

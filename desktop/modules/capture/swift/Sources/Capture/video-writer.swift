import AVFoundation
import ScreenCaptureKit
import VideoToolbox

/// 在一条有界采集队列上提交原生像素缓冲区，静止期间保持真实时间。
final class VideoWriter: NSObject, SCStreamOutput, SCStreamDelegate {
    let queue = DispatchQueue(label: "app.screencut.frames", qos: .userInitiated)
    private let writer: AVAssetWriter
    private let input: AVAssetWriterInput
    private let adaptor: AVAssetWriterInputPixelBufferAdaptor
    private let audio: AudioMixer?
    private let sessionID: String
    private let notify: @Sendable (Update) -> Void
    private let interval = CMTime(value: 1, timescale: 30)
    private var firstTime: CMTime?
    private var stopTime: CMTime?
    private var lastTime = CMTime.invalid
    private var lastSubmitted = CMTime.invalid
    private var lastImage: CVPixelBuffer?
    private var audioWarning = ""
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
        audio = try AudioMixer(writer: writer, request: request)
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
        let timestamp = hostTime(sample, clock: stream.synchronizationClock)
        guard timestamp.isNumeric else { return }
        if let stopTime, timestamp >= stopTime { return }
        let start = firstTime ?? timestamp
        let pts = timestamp - start
        guard !lastSubmitted.isValid || pts > lastSubmitted else { return }
        guard adaptor.append(image, withPresentationTime: pts) else {
            report(writer.error?.localizedDescription ?? "无法写入视频帧")
            return
        }
        stats.frames += 1
        if lastTime.isValid {
            stats.maxGapUs = max(stats.maxGapUs, Int64((pts - lastTime).seconds * 1_000_000))
        }
        lastTime = pts
        lastSubmitted = pts
        lastImage = image
        if firstTime == nil {
            firstTime = start
            do {
                try audio?.start(at: start)
            } catch {
                audioWarning = error.localizedDescription
            }
            report()
            let clock = DispatchSource.makeTimerSource(queue: queue)
            clock.schedule(deadline: .now() + .milliseconds(400), repeating: .milliseconds(400))
            clock.setEventHandler { [weak self] in self?.tick() }
            clock.resume()
            timer = clock
        }
    }

    /// 将各采集时钟的样本时间换算到停止命令使用的主机时钟。
    private func hostTime(_ sample: CMSampleBuffer, clock: CMClock?) -> CMTime {
        // 无独立时钟的流沿用原始主机时间戳。
        let time = sample.presentationTimeStamp
        return clock?.convertTime(time, to: CMClockGetHostTimeClock()) ?? time
    }

    /// 在画面队列中接收音频，不允许声音先于首帧开始。
    func mix(_ sample: CMSampleBuffer, clock: CMClock?, source: AudioMixer.Source) {
        // 停止前采集、稍后送到的声音仍能参与最后一段混音。
        guard accepting, let audio, sample.isValid, sample.dataReadiness == .ready else { return }
        let time = hostTime(sample, clock: clock)
        if let stopTime, time >= stopTime { return }
        do {
            try audio.mix(sample, at: time, source: source)
        } catch {
            warn(error.localizedDescription)
        }
    }

    /// 在静止画面期间继续写音频，给两路输入留出 200 毫秒的回调时间差。
    private func tick() {
        // 静止期间定期补帧，避免写入器等待视频轨而阻塞音频。补帧不计入有效更新。
        guard accepting, stopTime == nil, let firstTime else { return }
        if let audio, writer.status == .writing {
            let through = CMClockGetTime(CMClockGetHostTimeClock()) - firstTime - CMTime(value: 1, timescale: 5)
            if through - lastSubmitted > CMTime(value: 1, timescale: 2), let lastImage, input.isReadyForMoreMediaData {
                guard adaptor.append(lastImage, withPresentationTime: through) else {
                    report(writer.error?.localizedDescription ?? "无法写入静止画面。")
                    return
                }
                lastSubmitted = through
            }

            // 编码器繁忙时下次继续，实际写入失败则交给宿主收尾。
            do {
                _ = try audio.write(until: through)
                if audioWarning.isEmpty { audioWarning = audio.warning() }
            } catch {
                report(error.localizedDescription)
                return
            }
        }
        report()
    }

    /// 录音设备异常时只提示一次，继续保存其他可用内容。
    func warn(_ reason: String) {
        // 正常停止时音源关闭无需提示。
        guard accepting, stopTime == nil, audioWarning.isEmpty else { return }
        audioWarning = reason
        report()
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
        let interruption = writer.status == .failed ? writer.error?.localizedDescription ?? "编码失败" : reason
        if !interruption.isEmpty { accepting = false }
        if let firstTime {
            let elapsed = (stopTime ?? CMClockGetTime(CMClockGetHostTimeClock())) - firstTime
            stats.elapsedUs = max(0, Int64(elapsed.seconds * 1_000_000))
        }
        notify(Update(sessionID: sessionID, stats: stats, interruption: interruption, warning: audioWarning))
    }

    /// 先固定音画的共同终点，再等各采集设备排空。
    func stop(at time: CMTime) {
        // 停止等待期间不再按墙钟推进音轨。
        queue.async {
            self.stopTime = time
            self.timer?.cancel()
        }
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
        let end = try queue.sync {
            // 很短的录屏也要提示完全没有收到数据的音源。
            if let audio, firstTime != nil, audioWarning.isEmpty {
                audioWarning = audio.warning(finishing: true)
                if !audioWarning.isEmpty { report() }
            }
            accepting = false
            timer?.cancel()
            guard let firstTime, let lastImage, writer.status == .writing else {
                if writer.status == .writing { writer.cancelWriting() }
                throw writer.error ?? recordingError("未收到有效画面，请确认目标窗口未最小化。")
            }
            let end = max(lastSubmitted + interval, stopTime - firstTime)
            if end - interval > lastSubmitted, input.isReadyForMoreMediaData {
                guard adaptor.append(lastImage, withPresentationTime: end - interval) else {
                    throw writer.error ?? recordingError("无法保存最后一帧。")
                }
            }
            self.lastImage = nil
            stats.elapsedUs = Int64(end.seconds * 1_000_000)
            // 释放音频编码器对下一帧画面的等待，纯视频沿用会话终点封尾。
            if audio != nil { input.markAsFinished() }
            return end
        }

        // 采集队列已停止修改缓冲区，异步等待最后几包 AAC，避免丢失结尾的讲解。
        if let audio {
            let deadline = ContinuousClock.now + .seconds(2)
            while try !audio.write(until: end) {
                guard writer.status == .writing, ContinuousClock.now < deadline else {
                    throw writer.error ?? recordingError("等待音频编码超时。")
                }
                try await Task.sleep(for: .milliseconds(10))
            }
        }
        writer.endSession(atSourceTime: end)

        // 只有成功封装后才允许宿主检查临时文件。
        await writer.finishWriting()
        guard writer.status == .completed else {
            throw writer.error ?? recordingError("文件未保存，请检查磁盘剩余空间。")
        }
        return stats
    }
}

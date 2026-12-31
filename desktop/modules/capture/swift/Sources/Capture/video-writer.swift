import AVFoundation
import CoreImage
import ScreenCaptureKit
import VideoToolbox

/// 在一条有界采集队列上提交原生像素缓冲区，静止期间保持真实时间。
final class VideoWriter: NSObject, SCStreamOutput, SCStreamDelegate {
    let queue = DispatchQueue(label: "app.screencut.frames", qos: .userInitiated)
    private let writer: AVAssetWriter
    private let input: AVAssetWriterInput
    private let adaptor: AVAssetWriterInputPixelBufferAdaptor
    private let audio: AudioMixer?
    private let overlay: InputOverlay?
    private let filter: SCContentFilter
    private let configuration: SCStreamConfiguration
    private let sessionID: String
    private let notify: @Sendable (Update) -> Void
    private let interval: CMTime
    private let durationLimit: CMTime
    // 首帧确定零点，每次继续时将零点向后移动本次暂停的时长。
    private var origin: CMTime?
    private var pausedAt: CMTime?
    private var resumedAt = CMTime.zero
    private var stopTime: CMTime?
    private var lastTime = CMTime.invalid
    private var lastSubmitted = CMTime.invalid
    private var lastImage: CVPixelBuffer?
    private var warning = ""
    private var stats = Stats(elapsedUs: 0, frames: 0, dropped: 0, maxGapUs: 0)
    private var accepting = true
    private var timer: DispatchSourceTimer?
    private var overlayTimer: DispatchSourceTimer?

    /// 根据实际输出像素和录制帧率计算 HEVC 基准码率。
    private static func videoBitrate(_ request: Request, pixels: Int) -> Int {
        // 先算 30 FPS 下的 1080p 档码率，小选区按像素数降低上限。
        let bitrate1080p = min(5_800_000, pixels * 5)
        let base: Int
        switch request.resolution {
        case "720p":
            base = min(3_400_000, bitrate1080p)
        case "1080p":
            base = bitrate1080p
        default:
            // 超清和原画都按每像素每帧 0.10 bit 计算，以高清档码率保底。
            base = max(bitrate1080p, pixels * 3)
        }

        // 所有档位在 60 FPS 下增加一半码率。
        return request.frameRate == 60 ? base * 3 / 2 : base
    }

    /// 仅在当前尺寸的硬件编码器允许设置全部选项时返回 HEVC 前瞻参数。
    private static func lookAheadOptions(
        width: Int,
        height: Int,
        encoder: [String: Bool]
    ) -> [String: Any]? {
        // 提前分析转场，要求编码器优先保画质。量化参数兼顾滚动小字边缘和静止补帧体积。
        guard #available(macOS 15.0, *) else { return nil }
        let options: [String: Any] = [
            kVTCompressionPropertyKey_SuggestedLookAheadFrameCount as String: 4,
            kVTCompressionPropertyKey_PrioritizeEncodingSpeedOverQuality as String: false,
            kVTCompressionPropertyKey_SpatialAdaptiveQPLevel as String: kVTQPModulationLevel_Disable,
            kVTCompressionPropertyKey_MinAllowedFrameQP as String: 11
        ]

        // 按实际尺寸查询同一硬件编码器。任一选项不可用时沿用基准码率。
        var supported: CFDictionary?
        let status = VTCopySupportedPropertyDictionaryForEncoder(
            width: Int32(width),
            height: Int32(height),
            codecType: kCMVideoCodecType_HEVC,
            encoderSpecification: encoder as CFDictionary,
            encoderIDOut: nil,
            supportedPropertiesOut: &supported
        )
        guard status == noErr, let properties = supported as? [String: [String: Any]] else { return nil }
        for key in options.keys {
            let access = properties[key]?[kVTPropertyReadWriteStatusKey as String] as? String
            guard access == kVTPropertyReadWriteStatus_ReadWrite as String else { return nil }
        }
        return options
    }

    /// 按本次采集帧率配置 HEVC，仅需要叠加输入效果时准备合成缓冲区。
    init(
        request: Request,
        filter: SCContentFilter,
        configuration: SCStreamConfiguration,
        notify: @escaping @Sendable (Update) -> Void
    ) throws {
        // 录制时钟和定时终点都使用本次选择的参数。
        sessionID = request.sessionID
        self.notify = notify
        self.filter = filter
        self.configuration = configuration
        interval = configuration.minimumFrameInterval
        durationLimit = request.durationSeconds > 0
            ? CMTime(value: Int64(request.durationSeconds), timescale: 1)
            : .positiveInfinity

        // 能力查询和写入器使用相同的硬件要求与输出尺寸。
        let width = configuration.width
        let height = configuration.height
        let encoder = [
            kVTVideoEncoderSpecification_RequireHardwareAcceleratedVideoEncoder as String: true
        ]

        // 保持显示顺序写入，按实际提交的帧数限制关键帧间隔。
        let bitrate = Self.videoBitrate(request, pixels: width * height)
        let compression: [String: Any] = [
            AVVideoAverageBitRateKey: max(350_000, bitrate),
            AVVideoExpectedSourceFrameRateKey: request.frameRate,
            AVVideoMaxKeyFrameIntervalKey: 120,
            AVVideoAllowFrameReorderingKey: false
        ]
        var settings: [String: Any] = [
            AVVideoCodecKey: AVVideoCodecType.hevc,
            AVVideoWidthKey: width,
            AVVideoHeightKey: height,
            AVVideoEncoderSpecificationKey: encoder,
            AVVideoCompressionPropertiesKey: compression,
            AVVideoColorPropertiesKey: [
                AVVideoColorPrimariesKey: AVVideoColorPrimaries_ITU_R_709_2,
                AVVideoTransferFunctionKey: AVVideoTransferFunction_ITU_R_709_2,
                AVVideoYCbCrMatrixKey: AVVideoYCbCrMatrix_ITU_R_709_2
            ]
        ]

        // 先确认原有参数可用，写入器拒绝新组合时仍能正常录制。
        writer = try AVAssetWriter(outputURL: URL(fileURLWithPath: request.path), fileType: .mp4)
        guard writer.canApply(outputSettings: settings, forMediaType: .video) else {
            throw recordingError("设备无法使用当前 HEVC 编码参数，请降低画质或帧率。")
        }

        // 视频目标码率下调 22%，为音轨和码率波动留出余量，小选区仍保留原有下限。
        if var options = Self.lookAheadOptions(width: width, height: height, encoder: encoder) {
            options[AVVideoAverageBitRateKey] = max(350_000, bitrate * 78 / 100)
            var candidate = settings
            candidate[AVVideoCompressionPropertiesKey] = compression.merging(options) { _, value in value }
            if writer.canApply(outputSettings: candidate, forMediaType: .video) {
                // 采集流在写入器之后创建，仅启用 4 帧前瞻时额外预留两个采集缓冲区。
                configuration.queueDepth = 7
                settings = candidate
            }
        }

        // 第一张实际提交的画面是媒体零点。
        input = AVAssetWriterInput(mediaType: .video, outputSettings: settings)
        input.expectsMediaDataInRealTime = true
        // 没有鼠标效果和键帽时保持系统原帧直通。
        overlay = InputOverlay(request: request, width: width, height: height)
        let attributes: [String: Any]? = request.needsOverlay ? [
            kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_32BGRA,
            kCVPixelBufferWidthKey as String: width,
            kCVPixelBufferHeightKey as String: height,
            kCVPixelBufferIOSurfacePropertiesKey as String: [:]
        ] : nil
        adaptor = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: input, sourcePixelBufferAttributes: attributes)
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
        guard accepting, pausedAt == nil, type == .screen, sample.isValid,
              let attachments = CMSampleBufferGetSampleAttachmentsArray(sample, createIfNecessary: false)
                  as? [[SCStreamFrameInfo: Any]],
              let status = attachments.first?[.status] as? Int, status == SCFrameStatus.complete.rawValue,
              let image = sample.imageBuffer, sample.presentationTimeStamp.isNumeric else { return }
        guard writer.status == .writing else {
            report(writer.error?.localizedDescription ?? "视频编码中断")
            return
        }
        // 恢复后仍可能收到暂停期间采集的旧画面，不能计入丢帧或写入文件。
        let timestamp = hostTime(sample, clock: stream.synchronizationClock)
        guard timestamp.isNumeric, timestamp >= resumedAt else { return }
        if let stopTime, timestamp >= stopTime { return }
        guard input.isReadyForMoreMediaData else {
            stats.dropped += 1
            return
        }

        // 仅首帧成功后启动统计时钟，关键通知立即发送。
        let start = origin ?? timestamp
        let pts = timestamp - start
        guard !lastSubmitted.isValid || pts > lastSubmitted else { return }
        guard append(image, at: pts) else { return }
        stats.frames += 1
        if lastTime.isValid {
            stats.maxGapUs = max(stats.maxGapUs, Int64((pts - lastTime).seconds * 1_000_000))
        }
        lastTime = pts
        if origin == nil {
            origin = start
            do {
                try audio?.start(at: start)
            } catch {
                warning = error.localizedDescription
            }
            report()
            let clock = DispatchSource.makeTimerSource(queue: queue)
            clock.schedule(deadline: .now() + .milliseconds(400), repeating: .milliseconds(400))
            clock.setEventHandler { [weak self] in self?.tick() }
            clock.resume()
            timer = clock

            // 无音轨、窗口静止时也要更新指针位置并按时清除动画。
            if overlay != nil {
                let refresh = DispatchSource.makeTimerSource(queue: queue)
                refresh.schedule(deadline: .now() + interval.seconds, repeating: interval.seconds)
                refresh.setEventHandler { [weak self] in self?.refreshOverlay() }
                refresh.resume()
                overlayTimer = refresh
            }
        }
    }

    /// 在画面队列上一次性切换画面、按键和两路声音的时间边界。
    func setPaused(_ paused: Bool) async throws -> Stats {
        // 在队列中取时，保证此前已写入的画面都位于暂停点之前。
        try queue.sync {
            guard accepting, stopTime == nil, let origin, writer.status == .writing else {
                throw writer.error ?? recordingError("录制已中断。")
            }
            let now = CMClockGetTime(CMClockGetHostTimeClock())
            let elapsed = min(durationLimit, (pausedAt ?? now) - origin)
            if paused && pausedAt == nil {
                pausedAt = now
                overlay?.clear()
                audio?.pause(at: elapsed)
            } else if !paused && pausedAt != nil {
                // 用暂停点作为新片段的起点，所有时间戳仍属于同一条媒体时间轴。
                self.origin = now - elapsed
                resumedAt = now
                pausedAt = nil
                try audio?.start(at: now, offset: elapsed)
                refreshAfterResume(at: now, offset: elapsed)
            }
            stats.elapsedUs = max(0, Int64(elapsed.seconds * 1_000_000))
            return stats
        }
    }

    /// 暂停时切到静止画面后，系统可能不再推送变化帧，恢复时按原选区补取当前画面。
    private func refreshAfterResume(at time: CMTime, offset: CMTime) {
        // 不复用暂停期间的样本。正常视频流先到或用户再次暂停时，丢弃迟到的补帧。
        SCScreenshotManager.captureSampleBuffer(contentFilter: filter, configuration: configuration) { [weak self] sample, _ in
            guard let self, let image = sample?.imageBuffer,
                  CVPixelBufferGetWidth(image) == self.configuration.width,
                  CVPixelBufferGetHeight(image) == self.configuration.height,
                  CVPixelBufferGetPixelFormatType(image) == self.configuration.pixelFormat else { return }
            self.queue.async {
                guard self.accepting, self.stopTime == nil, self.pausedAt == nil, self.resumedAt == time,
                      self.lastTime < offset, let origin = self.origin, self.input.isReadyForMoreMediaData else { return }
                let pts = self.lastSubmitted < offset ? offset : CMClockGetTime(CMClockGetHostTimeClock()) - origin
                _ = self.append(image, at: pts)
            }
        }
    }

    /// 只在当前录制片段内接收按键，和画面共用录制时钟。
    func showKeys(_ labels: [String]?) {
        // 只把当前需要绘制的键名交给视频队列。
        let now = CMClockGetTime(CMClockGetHostTimeClock())
        queue.async {
            guard self.accepting, self.stopTime == nil, self.pausedAt == nil,
                  let origin = self.origin, now >= origin, now >= self.resumedAt else { return }
            self.overlay?.keys?.update(labels, at: (now - origin).seconds)
        }
    }

    /// 指针可在首帧到达前就位，离开录制区域时传入空图层。
    func showPointer(_ image: CIImage?) {
        // 采集与补帧在同一队列读取最近的指针位置。
        queue.async {
            guard self.accepting, self.stopTime == nil, self.pausedAt == nil else { return }
            self.overlay?.pointer = image
        }
    }

    /// 将点击时间换算为扣除暂停时长的视频时间。
    func showClick(at point: CGPoint) {
        // 丢弃开录前、暂停期间和停止后到达的点击。
        let now = CMClockGetTime(CMClockGetHostTimeClock())
        queue.async {
            guard self.accepting, self.stopTime == nil, self.pausedAt == nil,
                  let origin = self.origin, now >= origin, now >= self.resumedAt else { return }
            self.overlay?.click = (point, (now - origin).seconds)
        }
    }

    /// 真实画面没有及时更新时，用最后一张干净的窗口画面刷新输入效果。
    private func refreshOverlay() {
        // 为在途的采集帧留出一帧时间，避免补帧抢占实际画面的时间戳。
        guard accepting, stopTime == nil, pausedAt == nil, let overlay, let origin, let lastImage else { return }
        let pts = CMClockGetTime(CMClockGetHostTimeClock()) - origin - interval
        guard pts >= lastSubmitted + interval, overlay.needsFrame(at: pts.seconds),
              input.isReadyForMoreMediaData else { return }
        _ = append(lastImage, at: pts)
    }

    /// 采集帧、静止补帧和尾帧共用同一份输入效果状态。
    private func append(_ image: CVPixelBuffer, at pts: CMTime) -> Bool {
        // 宿主的停止命令仍在路上时，采集帧和静止补帧都不能越过定时终点。
        guard pts < durationLimit else { return false }

        // 临时无法合成图层时保留窗口画面，下一帧仍然可以重试。
        let output: CVPixelBuffer
        do {
            output = try overlay?.render(image, at: pts.seconds, pool: adaptor.pixelBufferPool) ?? image
        } catch {
            warn(error.localizedDescription)
            output = image
        }

        // 只有写入成功后才能推进时间，lastImage 始终保留无提示的原始画面。
        guard adaptor.append(output, withPresentationTime: pts) else {
            report(writer.error?.localizedDescription ?? "无法写入视频帧")
            return false
        }
        lastSubmitted = pts
        lastImage = image
        return true
    }

    /// 将各采集时钟的样本时间换算到停止命令使用的主机时钟。
    private func hostTime(_ sample: CMSampleBuffer, clock: CMClock?) -> CMTime {
        // 无独立时钟的流沿用原始主机时间戳。
        let time = sample.presentationTimeStamp
        return clock?.convertTime(time, to: CMClockGetHostTimeClock()) ?? time
    }

    /// 在画面队列中接收音频，不允许声音先于首帧开始。
    func mix(_ sample: CMSampleBuffer, clock: CMClock?, source: AudioMixer.Source) {
        // 暂停或停止前采集、稍后送到的声音仍能参与最后一段混音。
        guard accepting, let audio, sample.isValid, sample.dataReadiness == .ready else { return }
        let time = hostTime(sample, clock: clock)
        if let end = pausedAt ?? stopTime, time >= end { return }
        if let origin, time - origin >= durationLimit { return }
        do {
            try audio.mix(sample, at: time, source: source)
        } catch {
            warn(error.localizedDescription)
        }
    }

    /// 在静止画面期间继续写音频，给两路输入留出 200 毫秒的回调时间差。
    private func tick() {
        // 静止期间定期补帧，避免写入器等待视频轨而阻塞音频。补帧不计入有效更新。
        guard accepting, stopTime == nil, let origin else { return }
        if pausedAt != nil {
            if writer.status == .failed { report() }
            return
        }
        if let audio, writer.status == .writing {
            let elapsed = min(durationLimit, CMClockGetTime(CMClockGetHostTimeClock()) - origin)
            let through = elapsed - CMTime(value: 1, timescale: 5)
            if through - lastSubmitted > CMTime(value: 1, timescale: 2), let lastImage, input.isReadyForMoreMediaData {
                guard append(lastImage, at: through) else { return }
            }

            // 编码器繁忙时下次继续，实际写入失败则交给宿主收尾。
            do {
                _ = try audio.write(until: through)
                if warning.isEmpty { warning = audio.warning() }
            } catch {
                report(error.localizedDescription)
                return
            }
        }
        report()
    }

    /// 可选来源异常时只提示一次，继续保存其他可用内容。
    func warn(_ reason: String) {
        // 正常停止时关闭可选来源无需提示。
        guard accepting, stopTime == nil, warning.isEmpty else { return }
        warning = reason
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
        if let origin {
            let elapsed = min(durationLimit, (pausedAt ?? stopTime ?? CMClockGetTime(CMClockGetHostTimeClock())) - origin)
            stats.elapsedUs = max(0, Int64(elapsed.seconds * 1_000_000))
        }
        notify(Update(sessionID: sessionID, stats: stats, interruption: interruption, warning: warning))
    }

    /// 先固定音画的共同终点，再等各采集设备排空。
    func stop(at time: CMTime) {
        // 停止等待期间不再按墙钟推进音轨。
        queue.async {
            self.stopTime = self.pausedAt ?? time
            self.overlayTimer?.cancel()
            self.timer?.cancel()
        }
    }

    /// 释放未启动成功的采集资源。
    func cancel() {
        // 关闭定时器后再终止空写入器。
        queue.sync {
            accepting = false
            overlayTimer?.cancel()
            timer?.cancel()
            if writer.status == .writing { writer.cancelWriting() }
        }
    }

    /// 等待最后一帧和 MP4 索引写完，不在主线程等待采集队列。
    func finish() async throws -> Stats {
        // 停止时用最后一张画面覆盖静止区间，尾帧不计入有效更新数。
        let end = try queue.sync {
            // 很短的录屏也要提示完全没有收到数据的音源。
            if let audio, origin != nil, warning.isEmpty {
                warning = audio.warning(finishing: true)
                if !warning.isEmpty { report() }
            }
            accepting = false
            // 停止命令之后仍可能收到停止点之前采集的首帧。
            overlayTimer?.cancel()
            timer?.cancel()
            guard let origin, let stopTime, let lastImage, writer.status == .writing else {
                if writer.status == .writing { writer.cancelWriting() }
                throw writer.error ?? recordingError("未收到有效画面，请确认目标窗口未最小化。")
            }
            // 尾帧与 AAC 共同截止在本次媒体时长，提前手动停止时不补足定时目标。
            let end = min(durationLimit, max(lastSubmitted + interval, stopTime - origin))
            if end - interval > lastSubmitted, input.isReadyForMoreMediaData {
                guard append(lastImage, at: end - interval) else {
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

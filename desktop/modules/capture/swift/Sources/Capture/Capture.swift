import AppKit
import AVFoundation
import ScreenCaptureKit

/// 宿主就绪后创建录制器，授权由用户单独发起。
@MainActor func makeEngine() throws -> any Engine {
    // 选中目标前不创建媒体资源。
    MacRecorder()
}

/// 保留可直接显示给用户的系统错误说明。
func recordingError(_ message: String) -> NSError {
    // 原生桥读取本地化错误信息。
    NSError(domain: "app.screencut.capture", code: 1, userInfo: [NSLocalizedDescriptionKey: message])
}

/// 窗口枚举和按键焦点判断共用相同的层级与尺寸限制。
func isRecordableWindow(layer: Int, frame: CGRect) -> Bool {
    // macOS 标题栏上的共享标记可能与主窗口同在第 0 层，必须同时检查尺寸。
    layer == 0 && frame.width >= 32 && frame.height >= 32
}

/// 只持有本次枚举的系统窗口和当前采集资源。
@MainActor final class MacRecorder: Engine {
    private var targets: [String: SCWindow] = [:]
    private var notify: (@Sendable (Update) -> Void)?
    private var active: (id: String, stream: SCStream, audio: AudioCapture, keys: KeyDisplay?, writer: VideoWriter)?

    /// 枚举可录制的独立窗口，刷新时使旧引用失效。
    func sources() async throws -> Catalog {
        // 权限不足时不触发系统弹窗。
        targets.removeAll()
        guard CGPreflightScreenCaptureAccess() else {
            return Catalog(granted: false, canHideCursor: true, supportsAudio: true)
        }
        let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)

        // 过滤自己的宿主、桌面装饰和过小的浮层，窗口标识只在原生端使用。
        let windows = content.windows.compactMap { window -> Window? in
            guard let app = window.owningApplication, app.processID != getpid(),
                  isRecordableWindow(layer: window.windowLayer, frame: window.frame) else { return nil }
            let id = UUID().uuidString
            targets[id] = window
            let title = window.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let name = title.isEmpty || title == app.applicationName
                ? app.applicationName : "\(app.applicationName) · \(title)"
            return Window(
                id: id, name: name, width: Int(window.frame.width), height: Int(window.frame.height)
            )
        }
        return Catalog(granted: true, canHideCursor: true, supportsAudio: true, windows: windows)
    }

    /// 请求 macOS 屏幕录制权限。
    func requestAccess() -> Bool {
        // 已授权时直接刷新窗口即可。
        CGPreflightScreenCaptureAccess() || CGRequestScreenCaptureAccess()
    }

    /// 将采集队列的单向通知交给 Go 会话循环。
    func subscribe(notify: @escaping @Sendable (Update) -> Void) -> any Closer {
        // 订阅与宿主同寿命，页面重载不影响它。
        self.notify = notify
        return NativeCloser { [weak self] in
            MainActor.assumeIsolated { self?.notify = nil }
        }
    }

    /// 重新核对窗口与所属进程，使用独立窗口过滤器保留遮挡下的画面。
    func start(request: Request) async throws {
        // 刷新、撤销授权和来源消失都不能扩大采集范围。
        guard active == nil, let notify, CGPreflightScreenCaptureAccess(),
              let selected = targets[request.sourceID], let owner = selected.owningApplication
        else { throw recordingError("请检查屏幕录制权限并重新选择窗口。") }
        // 只为用户主动开启的功能请求权限，授权结束再复核窗口。
        if request.showKeys && !CGPreflightListenEventAccess() && !CGRequestListenEventAccess() {
            throw recordingError("请在「系统设置 → 隐私与安全性 → 输入监控」中允许本应用并重新打开，或关闭显示按键后重试。")
        }
        if request.microphone {
            guard await AVCaptureDevice.requestAccess(for: .audio) else {
                throw recordingError("请在「系统设置 → 隐私与安全性 → 麦克风」中允许录音，或关闭麦克风后重试。")
            }
        }
        let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
        guard let window = content.windows.first(where: {
            $0.windowID == selected.windowID && $0.owningApplication?.processID == owner.processID
        }) else { throw recordingError("目标窗口已关闭或最小化，请刷新后重新选择。") }
        let filter = SCContentFilter(desktopIndependentWindow: window)
        let config = try configuration(filter, request: request)

        // 文件名只来自宿主。原生启动失败时释放写入器，让 Go 处理未完成记录。
        let writer = try VideoWriter(request: request, width: config.width, height: config.height, notify: notify)
        let stream = SCStream(filter: filter, configuration: config, delegate: writer)
        let audio = AudioCapture(writer: writer)
        let keys = request.showKeys ? KeyDisplay(pid: owner.processID, windowID: window.windowID, writer: writer) : nil
        do {
            // 窗口流只负责画面，避免重复混入窗口所属应用的声音。
            try stream.addStreamOutput(writer, type: .screen, sampleHandlerQueue: writer.queue)
            try await audio.start(request: request, display: content.displays.first)
            try keys?.start()
            try await stream.startCapture()
            active = (request.sessionID, stream, audio, keys, writer)
        } catch {
            keys?.stop()
            await audio.stop()
            writer.cancel()
            throw error
        }
    }

    /// 以窗口当前的 Retina 倍率计算偶数编码尺寸。
    private func configuration(_ filter: SCContentFilter, request: Request) throws -> SCStreamConfiguration {
        // 保留原生分辨率，超过编码上限时等比缩小。
        let size = filter.contentRect.size
        guard size.width >= 32, size.height >= 32 else { throw recordingError("录制窗口太小。") }
        let scale = min(
            CGFloat(filter.pointPixelScale),
            4096 / max(size.width, size.height),
            sqrt((4096 * 2304) / (size.width * size.height))
        )
        let config = SCStreamConfiguration()
        config.width = Int(size.width * scale) / 2 * 2
        config.height = Int(size.height * scale) / 2 * 2
        config.minimumFrameInterval = CMTime(value: 1, timescale: 30)
        config.queueDepth = 5
        // 叠加键帽时使用可直接绘制的 BGRA，关闭后保持原来的 NV12 直通编码。
        config.pixelFormat = request.showKeys ? kCVPixelFormatType_32BGRA : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
        config.colorSpaceName = CGColorSpace.itur_709
        if !request.showKeys { config.colorMatrix = kCVImageBufferYCbCrMatrix_ITU_R_709_2 }
        // 只改变采集流里的指针，桌面操作保持不变。
        config.showsCursor = !request.hideCursor
        config.ignoreShadowsSingleWindow = true
        config.ignoreGlobalClipSingleWindow = true
        config.preservesAspectRatio = true
        return config
    }

    /// 在停止请求的媒体时刻封尾，系统已断流时仍排空编码器。
    func stop(sessionID: String) async throws -> Stats {
        // 迟到的命令不得释放新一轮采集资源。
        guard let active, active.id == sessionID else { throw recordingError("录制会话已失效。") }
        defer { self.active = nil }
        let end = CMClockGetTime(CMClockGetHostTimeClock())
        active.keys?.stop()
        active.writer.stop(at: end)
        try? await active.stream.stopCapture()
        await active.audio.stop()
        return try await active.writer.finish(at: end)
    }

    /// 重新打开原片或导出文件，确认轨道和时长可读。
    func inspect(path: String) async throws -> Media {
        // 不信任写入器估计的时长，也不接受只有容器头的文件。
        let asset = AVURLAsset(url: URL(fileURLWithPath: path))
        guard let track = try await asset.loadTracks(withMediaType: .video).first else {
            throw recordingError("没有可读取的视频轨。")
        }
        let size = try await track.load(.naturalSize)
        let duration = try await track.load(.timeRange).duration
        guard duration.isNumeric, duration.seconds > 0, size.width > 0, size.height > 0 else {
            throw recordingError("视频尺寸或时长无效。")
        }
        // 静音录屏允许没有音轨，只有非零时长的音轨才算成功写入。
        let audio = try await asset.loadTracks(withMediaType: .audio).first
        let audioDuration = try await audio?.load(.timeRange).duration
        return Media(
            durationUs: duration.convertScale(1_000_000, method: .default).value,
            width: Int(size.width),
            height: Int(size.height),
            hasAudio: (audioDuration?.seconds ?? 0) > 0
        )
    }
}

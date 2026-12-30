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

extension Request {
    // 默认指针由系统采集，只有放大或点击动画才需要额外的鼠标图层。
    var drawsPointer: Bool { !hideCursor && effects.pointerSize > 100 }
    var drawsClicks: Bool { !hideCursor && effects.clickEffect != "none" }
    var needsOverlay: Bool { showKeys || drawsPointer || drawsClicks }

    /// 画面裁剪与按键显示共用相对于所选显示器的录制范围。
    var cropRect: CGRect? {
        guard mode == "region" else { return nil }
        return CGRect(x: region.x, y: region.y, width: region.width, height: region.height)
    }
}

/// 只持有本次枚举的系统窗口和当前采集资源。
@MainActor final class MacRecorder: Engine {
    private let maxEdge = 4096
    private let maxPixels = 4096 * 2304
    private var targets: [String: SCWindow] = [:]
    private var displays: [String: Display] = [:]
    private var notify: (@Sendable (Update) -> Void)?
    private var active: (
        id: String, stream: SCStream, audio: AudioCapture,
        keys: KeyDisplay?, pointer: PointerDisplay?, writer: VideoWriter
    )?

    /// 为一次预选分配临时引用，窗口按桌面前后顺序排列，方便鼠标点选。
    func sources() async throws -> Catalog {
        // 未授权时不读取窗口信息，系统授权只由用户点击触发。
        guard CGPreflightScreenCaptureAccess() else {
            targets.removeAll()
            displays.removeAll()
            return Catalog(
                granted: false,
                canHideCursor: true,
                supportsAudio: true,
                maxEdge: maxEdge,
                maxPixels: maxPixels
            )
        }
        let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
        try Task.checkCancellation()

        // AppKit 提供名称与缩放。采集和点选均用屏幕左上角坐标，兼容负坐标副屏。
        targets.removeAll()
        displays.removeAll()
        let screens = NSScreen.screens.compactMap { screen -> Display? in
            guard let number = screen.deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? NSNumber,
                  let display = content.displays.first(where: { $0.displayID == number.uint32Value }) else { return nil }
            let frame = display.frame
            let source = Source(
                id: UUID().uuidString,
                name: screen.localizedName,
                x: Int(frame.minX),
                y: Int(frame.minY),
                width: Int(frame.width),
                height: Int(frame.height),
                scale: Double(screen.backingScaleFactor)
            )
            let item = Display(systemID: number.int64Value, source: source)
            displays[source.id] = item
            return item
        }

        // 遮挡窗口仍可从下拉列表中选择，排除本应用和桌面装饰层。
        let ordered = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID)
            as? [[String: Any]] ?? []
        let ids = ordered.compactMap { $0[kCGWindowNumber as String] as? CGWindowID }
        let order = Dictionary(uniqueKeysWithValues: ids.enumerated().map { ($1, $0) })
        let windows = content.windows.sorted {
            (order[$0.windowID] ?? Int.max) < (order[$1.windowID] ?? Int.max)
        }.compactMap { window -> Source? in
            guard let app = window.owningApplication, app.processID != getpid(),
                  isRecordableWindow(layer: window.windowLayer, frame: window.frame) else { return nil }
            let id = UUID().uuidString
            targets[id] = window
            let title = window.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let name = title.isEmpty || title == app.applicationName
                ? app.applicationName : "\(app.applicationName) · \(title)"
            return Source(
                id: id,
                name: name,
                x: Int(window.frame.minX),
                y: Int(window.frame.minY),
                width: Int(window.frame.width),
                height: Int(window.frame.height),
                scale: Double(SCContentFilter(desktopIndependentWindow: window).pointPixelScale)
            )
        }
        return Catalog(
            granted: true,
            canHideCursor: true,
            supportsAudio: true,
            maxEdge: maxEdge,
            maxPixels: maxPixels,
            displays: screens,
            windows: windows
        )
    }

    /// 请求 macOS 屏幕录制权限。
    func requestAccess() -> Bool {
        // 已授权时直接刷新窗口即可。
        CGPreflightScreenCaptureAccess() || CGRequestScreenCaptureAccess()
    }

    /// 在开始倒数之前完成可选授权，不打开采集流或创建原片。
    func prepareAccess(showKeys: Bool, microphone: Bool) async throws {
        // 只申请用户本次主动启用的输入权限。
        if showKeys && !CGPreflightListenEventAccess() && !CGRequestListenEventAccess() {
            throw recordingError("请在「系统设置 → 隐私与安全性 → 输入监控」中允许本应用并重新打开，或关闭「显示按键」后重试。")
        }
        if microphone {
            guard await AVCaptureDevice.requestAccess(for: .audio) else {
                throw recordingError("请在「系统设置 → 隐私与安全性 → 麦克风」中允许录音，或关闭麦克风后重试。")
            }
        }
    }

    /// 将采集队列的单向通知交给 Go 会话循环。
    func subscribe(notify: @escaping @Sendable (Update) -> Void) -> any Closer {
        // 订阅与宿主同寿命，页面重载不影响它。
        self.notify = notify
        return NativeCloser { [weak self] in
            MainActor.assumeIsolated { self?.notify = nil }
        }
    }

    /// 授权结束后重新核对目标，来源失效时绝不自动改录整屏。
    func start(request: Request) async throws {
        // 倒计时期间权限和窗口都可能发生变化，启动前重新核对。
        guard active == nil, let notify, CGPreflightScreenCaptureAccess() else {
            throw recordingError("请检查屏幕录制权限并重新选择目标。")
        }

        let content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
        let filter: SCContentFilter
        let audioDisplay: SCDisplay?
        let inputTarget: InputTarget
        if request.mode == "window" {
            // 只按原进程和窗口编号匹配，保留被其他应用遮挡时的独立窗口采集。
            guard let selected = targets[request.sourceID], let owner = selected.owningApplication,
                  let window = content.windows.first(where: {
                      $0.windowID == selected.windowID && $0.owningApplication?.processID == owner.processID
                  }) else { throw recordingError("目标窗口已关闭或最小化，请重新选择。") }
            filter = SCContentFilter(desktopIndependentWindow: window)
            audioDisplay = content.displays.first
            inputTarget = .window(pid: owner.processID, id: window.windowID)
        } else {
            // 显示器的尺寸或缩放变化会使框选位置失效，不能沿用旧坐标。
            guard request.mode == "display" || request.mode == "region",
                  let selected = displays[request.sourceID],
                  let display = content.displays.first(where: { Int64($0.displayID) == selected.systemID })
            else { throw recordingError("显示器已断开，请重新选择。") }
            let excluded = content.applications.filter { $0.processID == getpid() }
            filter = SCContentFilter(display: display, excludingApplications: excluded, exceptingWindows: [])
            filter.includeMenuBar = true
            guard Int(filter.contentRect.width) == selected.source.width,
                  Int(filter.contentRect.height) == selected.source.height,
                  Double(filter.pointPixelScale) == selected.source.scale else {
                throw recordingError("显示器设置已变更，请重新选择录制范围。")
            }
            audioDisplay = display

            // 前台窗口使用桌面坐标，副屏原点可能为负，选区无需再乘 Retina 倍率。
            let frame = display.frame
            inputTarget = .area(request.cropRect?.offsetBy(dx: frame.minX, dy: frame.minY) ?? frame)
        }
        let config = try configuration(filter, request: request)

        // 文件名只来自宿主。原生启动失败时释放写入器，让 Go 处理未完成记录。
        let writer = try VideoWriter(request: request, filter: filter, configuration: config, notify: notify)
        let stream = SCStream(filter: filter, configuration: config, delegate: writer)
        let audio = AudioCapture(writer: writer)
        let keys = request.showKeys ? KeyDisplay(target: inputTarget, writer: writer, effects: request.effects) : nil
        let pointer = PointerDisplay(target: inputTarget, writer: writer, request: request, configuration: config)
        do {
            // 画面流与系统声音独立，三种模式使用相同的混音流程。
            try stream.addStreamOutput(writer, type: .screen, sampleHandlerQueue: writer.queue)
            try await audio.start(request: request, display: audioDisplay)
            try keys?.start()
            try pointer?.start()
            try await stream.startCapture()
            active = (request.sessionID, stream, audio, keys, pointer, writer)
        } catch {
            keys?.stop()
            pointer?.stop()
            await audio.stop()
            writer.cancel()
            throw error
        }
    }

    /// 先裁切显示器内的逻辑坐标，再按 Retina 倍率计算偶数编码尺寸。
    private func configuration(_ filter: SCContentFilter, request: Request) throws -> SCStreamConfiguration {
        // 只允许在所选显示器内截取有效的矩形。
        let config = SCStreamConfiguration()
        var size = filter.contentRect.size
        if let rect = request.cropRect {
            guard rect.size.width >= 32, rect.size.height >= 32, CGRect(origin: .zero, size: size).contains(rect)
            else { throw recordingError("选区无效，请重新框选。") }
            config.sourceRect = rect
            size = rect.size
        }

        // 先换算来源像素，再按长短边限幅，竖屏和非标准比例选区都保留完整范围。
        guard size.width >= 32, size.height >= 32 else { throw recordingError("录制目标太小。") }
        let width = size.width * CGFloat(filter.pointPixelScale)
        let height = size.height * CGFloat(filter.pointPixelScale)
        let long = max(width, height)
        let short = min(width, height)
        let scale: CGFloat
        switch request.resolution {
        case "720p":
            scale = min(1, 1280 / long, 720 / short)
        case "1080p":
            scale = min(1, 1920 / long, 1080 / short)
        case "1440p":
            scale = min(1, 2560 / long, 1440 / short)
        case "original":
            scale = 1
        default:
            throw recordingError("请重新选择录制画质。")
        }

        // 不缩放时只补齐奇数边，按开录时的尺寸再次检查编码上限。
        if scale == 1 {
            config.width = Int(ceil(width / 2)) * 2
            config.height = Int(ceil(height / 2)) * 2
            guard max(config.width, config.height) <= maxEdge, config.width * config.height <= maxPixels else {
                throw recordingError("当前范围无法使用原画，请改选超清或缩小录制范围。")
            }
        } else {
            // 消除乘除的浮点误差，再向下对齐偶数边。
            config.width = max(2, Int(width * scale + 1e-7) / 2 * 2)
            config.height = max(2, Int(height * scale + 1e-7) / 2 * 2)
        }
        config.minimumFrameInterval = CMTime(value: 1, timescale: CMTimeScale(request.frameRate))
        config.queueDepth = 5
        // 鼠标效果和键帽共用 BGRA 图层，全部关闭时保持 NV12 直通编码。
        config.pixelFormat = request.needsOverlay ? kCVPixelFormatType_32BGRA : kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
        config.colorSpaceName = CGColorSpace.itur_709
        if !request.needsOverlay { config.colorMatrix = kCVImageBufferYCbCrMatrix_ITU_R_709_2 }
        // 放大时只在编码画面里重绘一次指针，桌面上的系统指针保持不变。
        config.showsCursor = !request.hideCursor && !request.drawsPointer
        if request.mode == "window" {
            // 独立窗口优先取最高可用的源分辨率，再按所选输出尺寸缩放。
            config.captureResolution = .best
            config.ignoreShadowsSingleWindow = true
            config.ignoreGlobalClipSingleWindow = true
        }
        config.scalesToFit = true
        config.preservesAspectRatio = true
        return config
    }

    /// 只切换本次会话的写入状态，保留已经选定的采集范围和设备。
    func setPaused(sessionID: String, paused: Bool) async throws -> Stats {
        // 暂停期间不接收按键，恢复时等媒体时钟生效后再开始监听。
        guard let active, active.id == sessionID else { throw recordingError("录制会话已失效。") }
        if paused {
            active.keys?.setPaused(true)
            active.pointer?.stop()
        }
        let stats = try await active.writer.setPaused(paused)
        if !paused {
            active.keys?.setPaused(false)
            try active.pointer?.start()
        }
        return stats
    }

    /// 在停止请求的媒体时刻封尾，系统已断流时仍排空编码器。
    func stop(sessionID: String) async throws -> Stats {
        // 迟到的命令不得释放新一轮采集资源。
        guard let active, active.id == sessionID else { throw recordingError("录制会话已失效。") }
        defer { self.active = nil }
        let end = CMClockGetTime(CMClockGetHostTimeClock())
        active.keys?.stop()
        active.pointer?.stop()
        active.writer.stop(at: end)
        try? await active.stream.stopCapture()
        await active.audio.stop()
        return try await active.writer.finish()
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

import AppKit
import ScreenCaptureKit

/// MyGo 在应用主线程创建平台录制器。
@MainActor func makeEngine() throws -> any Engine {
    // 只在用户要求录制时创建采集流。
    MacRecorder()
}

/// 向 Go 和前端传递可以直接显示的失败原因。
func recordingError(_ message: String) -> NSError {
    // MyGo 将系统错误的本地化描述传递给调用者。
    NSError(domain: "app.screencut.capture", code: 1, userInfo: [NSLocalizedDescriptionKey: message])
}

extension NSScreen {
    /// 取得与 ScreenCaptureKit 一致的显示器标识。
    var displayID: Int {
        // 避免按显示器排列顺序关联屏幕。
        (deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? NSNumber)?.intValue ?? 0
    }
}

/// 在主线程处理系统授权、窗口选择和录制生命周期。
@MainActor final class MacRecorder: Engine {
    private var stream: SCStream?
    private var sink: VideoWriter?
    private var scene: DemoScene?
    private var indicator: RecordingIndicator?
    private var demoTask: Task<Void, Never>?
    private var finishing: Task<Report, Error>?
    private var picker: RegionPicker?
    private var previous = Report(
        active: false, file: "", width: 0, height: 0, seconds: 0, bytes: 0, frames: 0, dropped: 0, warning: ""
    )

    /// 读取可见窗口，未授权时只返回显示器信息。
    func sources() async throws -> Catalog {
        // 系统显示器列表无需录屏权限，自测也不需要读取其他应用。
        let displays = NSScreen.screens.map { screen in
            Source(
                id: screen.displayID, name: screen.localizedName,
                width: Int(screen.frame.width), height: Int(screen.frame.height),
                scale: screen.backingScaleFactor
            )
        }
        guard CGPreflightScreenCaptureAccess() else {
            return Catalog(granted: false, displays: displays)
        }

        // 过滤桌面装饰、工具浮层和自己的录制控制台。
        let available = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
        let windows = available.windows.compactMap { window -> Source? in
            guard let app = window.owningApplication, app.processID != getpid(),
                  window.windowLayer == 0, window.frame.width >= 32, window.frame.height >= 32 else { return nil }
            let title = window.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let name = title.isEmpty || app.applicationName == title
                ? app.applicationName : "\(app.applicationName) · \(title)"
            let scale = SCContentFilter(desktopIndependentWindow: window).pointPixelScale
            return Source(
                id: Int(window.windowID), name: name, width: Int(window.frame.width),
                height: Int(window.frame.height), scale: Double(scale)
            )
        }
        return Catalog(granted: true, displays: displays, windows: windows)
    }

    /// 仅在用户点击授权按钮时调用系统权限请求。
    func requestAccess() -> Bool {
        // 已授权时跳过弹窗。
        CGPreflightScreenCaptureAccess() || CGRequestScreenCaptureAccess()
    }

    /// 在选中的显示器上展示临时选区面板。
    func pickRegion(displayID: Int) async throws -> Region {
        // 显示器变化后不能用旧屏幕的位置裁剪新画面。
        guard picker == nil, stream == nil, let screen = NSScreen.screens.first(where: { $0.displayID == displayID })
        else { throw recordingError("无法选择区域，请刷新显示器。") }
        let overlay = RegionPicker(screen: screen)
        picker = overlay
        defer { picker = nil }
        return await overlay.pick()
    }

    /// 按用户选择构造采集过滤器，找不到目标时禁止回退为整屏采集。
    private func filter(for options: Options) async throws -> SCContentFilter {
        // 自测只查询当前进程，目标始终限定在新建的合成窗口。
        if options.mode == "demo" {
            let sample = DemoScene()
            scene = sample
            // 窗口刚出现时，系统可能已分配编号但尚未发布最终尺寸。
            for _ in 0..<20 {
                try await Task.sleep(for: .milliseconds(50))
                let available = try await SCShareableContent.currentProcess
                if let window = available.windows.first(where: { Int($0.windowID) == sample.windowID }),
                   window.frame.size == sample.size {
                    let filter = SCContentFilter(desktopIndependentWindow: window)
                    if filter.contentRect.size == sample.size { return filter }
                }
            }
            throw recordingError("自测窗口未就绪，请返回当前桌面后重试。")
        }

        // 每次启动重新核对目标，防止选择后窗口被关闭。
        guard CGPreflightScreenCaptureAccess() else { throw recordingError("请先允许屏幕录制并重新打开应用。") }
        let available = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: true)
        if options.mode == "window" {
            guard let window = available.windows.first(where: { Int($0.windowID) == options.sourceID }),
                  window.owningApplication?.processID != getpid()
            else { throw recordingError("目标窗口已关闭或最小化，请刷新后重新选择。") }
            return SCContentFilter(desktopIndependentWindow: window)
        }

        // 全屏和选区排除控制台，避免把停止按钮录进视频。
        guard ["display", "region"].contains(options.mode),
              let display = available.displays.first(where: { Int($0.displayID) == options.sourceID })
        else { throw recordingError("显示器已断开，请刷新后重新选择。") }
        let excluded = available.applications.filter { $0.processID == getpid() }
        return SCContentFilter(display: display, excludingApplications: excluded, exceptingWindows: [])
    }

    /// 将逻辑点转换为 Retina 像素，并限制在硬件编码尺寸内。
    private func configuration(_ options: Options, _ filter: SCContentFilter) throws -> SCStreamConfiguration {
        // 框选使用显示器内的左上角坐标，拒绝越界和过小的矩形。
        let config = SCStreamConfiguration()
        var size = filter.contentRect.size
        if options.mode == "region" {
            let r = options.region
            let rect = CGRect(x: r.x, y: r.y, width: r.width, height: r.height)
            guard r.width >= 32, r.height >= 32, CGRect(origin: .zero, size: size).contains(rect)
            else { throw recordingError("录制区域无效，请重新框选。") }
            config.sourceRect = rect
            size = rect.size
        }
        guard size.width >= 32, size.height >= 32 else { throw recordingError("录制目标太小。") }

        // 保持比例，偶数尺寸适配 4:2:0。高分屏超过上限时才缩放。
        let scale = min(
            CGFloat(filter.pointPixelScale),
            4096 / max(size.width, size.height),
            sqrt((4096 * 2304) / (size.width * size.height))
        )
        config.width = Int(size.width * scale) / 2 * 2
        config.height = Int(size.height * scale) / 2 * 2
        config.minimumFrameInterval = CMTime(value: 1, timescale: CMTimeScale(options.frameRate))
        config.queueDepth = 5
        config.pixelFormat = kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
        config.colorSpaceName = CGColorSpace.itur_709
        config.colorMatrix = kCVImageBufferYCbCrMatrix_ITU_R_709_2
        config.showsCursor = options.mode != "demo"
        config.ignoreShadowsSingleWindow = true
        config.ignoreGlobalClipSingleWindow = true
        config.preservesAspectRatio = true
        config.capturesAudio = false
        return config
    }

    /// 在影片目录中以独立文件启动新的采集流。
    func start(options: Options) async throws -> Report {
        // 校验来自网页的参数，避免把任意值传给系统编码器。
        guard stream == nil, picker == nil, [30, 60].contains(options.frameRate),
              ["h264", "hevc"].contains(options.codec) else { throw recordingError("录制状态或参数无效。") }
        do {
            let target = try await filter(for: options)
            let config = try configuration(options, target)
            let folder = URL.moviesDirectory.appending(path: "Screen Cut", directoryHint: .isDirectory)
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            let format = DateFormatter()
            format.dateFormat = "yyyy-MM-dd HH.mm.ss"
            let name = options.mode == "demo" ? "遮挡自测" : "Screen Cut"
            let url = folder.appending(path: "\(name) \(format.string(from: Date()))-\(UUID().uuidString.prefix(6)).mp4")

            // 由独立队列接收帧，系统中断时也要封装已经录到的内容。
            let output = try VideoWriter(url: url, width: config.width, height: config.height, options: options)
            sink = output
            let capture = SCStream(filter: target, configuration: config, delegate: output)
            stream = capture
            output.interrupted = { [weak self, weak output] reason in
                Task { @MainActor in
                    guard let self, let output, self.sink === output else { return }
                    _ = try? await self.finish(warning: reason)
                }
            }
            try capture.addStreamOutput(output, type: .screen, sampleHandlerQueue: output.queue)
            try await capture.startCapture()
            indicator = RecordingIndicator { [weak self] in
                Task { _ = try? await self?.stop() }
            }

            // 自测和正常录屏共用编码路径，只有自测带固定的结束时间。
            if let scene {
                scene.run()
                demoTask = Task { [weak self] in
                    do {
                        try await Task.sleep(for: .seconds(DemoScene.duration), tolerance: .milliseconds(1))
                    } catch {
                        return
                    }
                    _ = try? await self?.stop()
                }
            }
            return status()
        } catch {
            // 启动中断时不留下空文件和测试窗口。
            sink?.cancel()
            reset()
            throw error
        }
    }

    /// 停止当前录制，等候文件完成封装。
    func stop() async throws -> Report {
        // 用户主动结束时不添加中断警告。
        try await finish(warning: "")
    }

    /// 多个结束请求等待同一个写入任务，避免重复封装。
    private func finish(warning: String) async throws -> Report {
        // 系统菜单、测试倒计时和停止按钮可能同时生效。
        if let finishing { return try await finishing.value }
        guard let stream, let sink else { return previous }
        let end = CMClockGetTime(CMClockGetHostTimeClock())
        let task = Task<Report, Error> {
            // 先停止输入，再在串行队列里排空缓冲区。
            defer { reset() }
            try? await stream.stopCapture()
            do {
                previous = try await sink.finish(at: end)
                previous.warning = warning
                return previous
            } catch {
                // 未能正确封装时不向用户提供损坏的文件。
                sink.cancel()
                previous = Report(
                    active: false, file: "", width: 0, height: 0, seconds: 0,
                    bytes: 0, frames: 0, dropped: 0, warning: error.localizedDescription
                )
                throw error
            }
        }
        finishing = task
        return try await task.value
    }

    /// 清理本次录制，保留已完成文件的报告。
    private func reset() {
        // 手动提前结束自测时，旧倒计时不得影响下一次录制。
        demoTask?.cancel()
        demoTask = nil
        indicator?.remove()
        indicator = nil
        scene?.close()
        scene = nil
        stream = nil
        sink = nil
        finishing = nil
    }

    /// 获取实际采集进度或上一个已保存文件。
    func status() -> Report {
        // 录制中直接读取写入器统计。
        sink?.snapshot() ?? previous
    }
}

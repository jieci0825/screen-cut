import AVFoundation
import ScreenCaptureKit

/// 两个音源独立启停，样本和窗口画面按同一条队列交给写入器。
final class AudioCapture: NSObject, SCStreamOutput, SCStreamDelegate, AVCaptureAudioDataOutputSampleBufferDelegate {
    private let writer: VideoWriter
    private var system: SCStream?
    private var microphone: AVCaptureSession?

    /// 只有本次会话的写入器能收到这些声音。
    init(writer: VideoWriter) {
        // 枚举窗口和关闭音源时都不打开设备。
        self.writer = writer
    }

    /// 先打开所选音源，避免视频已经开始后才发现设备不可用。
    func start(request: Request, display: SCDisplay?) async throws {
        // 打开蓝牙麦克风可能切换播放设备，先确定输入，再开始采集系统声音。
        if request.microphone {
            let session = try makeMicrophone()
            microphone = session
            session.startRunning()
            guard session.isRunning else {
                throw recordingError("无法启动麦克风，请检查默认输入设备或关闭麦克风。")
            }
        }

        // 单窗口过滤器只能收到所属应用的声音，单独的系统流只订阅音频输出。
        if request.systemAudio {
            guard let display else { throw recordingError("无法获取系统声音，请检查显示器或关闭系统声音。") }
            let filter = SCContentFilter(display: display, excludingWindows: [])
            let config = SCStreamConfiguration()
            config.capturesAudio = true
            config.excludesCurrentProcessAudio = true
            config.sampleRate = AudioMixer.sampleRate
            config.channelCount = 2
            config.width = 2
            config.height = 2
            config.minimumFrameInterval = CMTime(value: 1, timescale: 1)
            let stream = SCStream(filter: filter, configuration: config, delegate: self)
            system = stream
            do {
                try stream.addStreamOutput(self, type: .audio, sampleHandlerQueue: writer.queue)
                try await stream.startCapture()
            } catch {
                throw recordingError("无法录制系统声音，请检查「录屏与系统录音」权限或关闭系统声音。\(error.localizedDescription)")
            }
        }
    }

    /// 将默认输入设备转换成 48 kHz 单声道浮点样本。
    private func makeMicrophone() throws -> AVCaptureSession {
        // 授权后仍需确认默认输入设备可用。
        guard let device = AVCaptureDevice.default(for: .audio) else {
            throw recordingError("未找到麦克风，请连接输入设备或关闭麦克风。")
        }
        let session = AVCaptureSession()
        let input = try AVCaptureDeviceInput(device: device)
        guard session.canAddInput(input) else { throw recordingError("无法打开默认麦克风。") }
        session.addInput(input)

        // 单声道讲话在混音时复制到左右耳，避免只从一侧播放。
        let output = AVCaptureAudioDataOutput()
        output.audioSettings = [
            AVFormatIDKey: kAudioFormatLinearPCM,
            AVSampleRateKey: AudioMixer.sampleRate,
            AVNumberOfChannelsKey: 1,
            AVLinearPCMBitDepthKey: 32,
            AVLinearPCMIsFloatKey: true,
            AVLinearPCMIsBigEndianKey: false,
            AVLinearPCMIsNonInterleaved: false
        ]
        guard session.canAddOutput(output) else { throw recordingError("无法读取麦克风声音。") }
        session.addOutput(output)
        output.setSampleBufferDelegate(self, queue: writer.queue)
        return session
    }

    /// 使用各自的采集时钟对齐系统声音和首帧。
    func stream(_ stream: SCStream, didOutputSampleBuffer sample: CMSampleBuffer, of type: SCStreamOutputType) {
        // 系统流不向视频编码器提交任何屏幕内容。
        guard type == .audio else { return }
        writer.mix(sample, clock: stream.synchronizationClock, source: .system)
    }

    /// 麦克风使用采集会话的时钟，蓝牙设备的回调时间可能明显晚于采样时间。
    func captureOutput(_ output: AVCaptureOutput, didOutput sample: CMSampleBuffer, from connection: AVCaptureConnection) {
        // 与系统音频一样，只在写入器的队列中访问混音缓冲区。
        writer.mix(sample, clock: microphone?.synchronizationClock, source: .microphone)
    }

    /// 系统音频中断后保留窗口画面和仍可用的麦克风。
    func stream(_ stream: SCStream, didStopWithError error: Error) {
        // 在采集队列上通知，避免和正常停止竞争。
        writer.queue.async { [writer] in
            writer.warn("系统声音已中断。\(error.localizedDescription)")
        }
    }

    /// 正常停止和启动失败均释放已经打开的设备。
    func stop() async {
        // 停止后移除输出，释放系统流持有的回调。
        microphone?.stopRunning()
        if let system {
            try? await system.stopCapture()
            try? system.removeStreamOutput(self, type: .audio)
        }
    }
}

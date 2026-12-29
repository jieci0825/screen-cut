import AVFoundation

/// 以首帧为零点混合两路 48 kHz 声音。只有写入队列能修改尚未编码的样本。
final class AudioMixer {
    enum Source {
        case system
        case microphone
    }

    // 每段只接收对应采样区间内的声音，暂停期间不分配缓冲区。
    private struct Segment {
        let origin: CMTime
        let start: Int
        var end: Int?
    }

    static let sampleRate = 48_000
    private static let timescale = CMTimeScale(sampleRate)
    private let input: AVAssetWriterInput
    private let format: AVAudioFormat
    private let gain: Float
    private var segments: [Segment] = []
    private var pending: [(sample: CMSampleBuffer, time: CMTime, source: Source)] = []
    private var systemEnd: Int?
    private var microphoneEnd: Int?
    private var cursor = 0
    private var frames: [SIMD2<Float>]

    /// 两项都关闭时不创建音轨，否则始终写入一条立体声 AAC 音轨。
    init?(writer: AVAssetWriter, request: Request) throws {
        // 同时录制两路时留出混音余量，未开启的音源无需监测中断。
        guard request.systemAudio || request.microphone else { return nil }
        frames = Array(repeating: .zero, count: Self.sampleRate * 2)
        systemEnd = request.systemAudio ? 0 : nil
        microphoneEnd = request.microphone ? 0 : nil
        gain = request.systemAudio && request.microphone ? 0.75 : 1
        guard let format = AVAudioFormat(
            commonFormat: .pcmFormatFloat32,
            sampleRate: Double(Self.sampleRate),
            channels: 2,
            interleaved: true
        ) else { throw recordingError("无法创建混音格式。") }
        self.format = format

        // 在视频写入器启动前注册音轨，原片可直接在播放器中听到两路声音。
        let settings: [String: Any] = [
            AVFormatIDKey: kAudioFormatMPEG4AAC,
            AVSampleRateKey: Self.sampleRate,
            AVNumberOfChannelsKey: 2,
            AVEncoderBitRateKey: 160_000
        ]
        input = AVAssetWriterInput(mediaType: .audio, outputSettings: settings, sourceFormatHint: format.formatDescription)
        input.expectsMediaDataInRealTime = true
        guard writer.canAdd(input) else { throw recordingError("无法创建 AAC 音轨。") }
        writer.add(input)
    }

    /// 将首帧或恢复时的主机时间对齐到同一条音轨。
    func start(at time: CMTime, offset: CMTime = .zero) throws {
        // 只保留还可能收到迟到音频的区间，已编码的部分无需再次混音。
        segments.removeAll { ($0.end ?? Int.max) <= cursor }
        segments.append(Segment(
            origin: time - offset,
            start: Int(offset.convertScale(Self.timescale, method: .default).value)
        ))

        // 首帧之前暂存的声音只在第一次开始时存在。
        defer { pending.removeAll() }
        for packet in pending {
            try mix(packet.sample, at: packet.time, source: packet.source)
        }
    }

    /// 封住当前片段，裁掉已经进入缓冲区却越过暂停点的采样。
    func pause(at elapsed: CMTime) {
        // 两路音源使用相同的截止位置，恢复后从这里接着混音。
        guard let index = segments.indices.last else { return }
        let end = max(cursor, Int(elapsed.convertScale(Self.timescale, method: .default).value))
        segments[index].end = end
        let buffered = max(systemEnd ?? 0, microphoneEnd ?? 0)
        guard buffered > end else { return }
        for position in end..<buffered {
            frames[position % frames.count] = .zero
        }
        systemEnd = systemEnd.map { min($0, end) }
        microphoneEnd = microphoneEnd.map { min($0, end) }
    }

    /// 按采样位置叠加声音，裁掉首帧之前、已写入或同一音源重复的部分。
    func mix(_ sample: CMSampleBuffer, at time: CMTime, source: Source) throws {
        // 画面回调可能晚于同一时刻的声音。等待首帧时只暂存最近的音频包。
        guard time.isNumeric, sample.numSamples > 0 else { return }
        guard !segments.isEmpty else {
            if pending.count == 32 { pending.removeFirst() }
            pending.append((sample, time, source))
            return
        }

        // 以采样时间裁开跨边界的音频包，即使在恢复后才收到也不会混入暂停期间的声音。
        for segment in segments {
            let start = Int((time - segment.origin).convertScale(Self.timescale, method: .default).value)
            let previous = source == .system ? systemEnd : microphoneEnd
            let first = max(cursor, previous ?? 0, segment.start, start)
            let end = min(start + sample.numSamples, segment.end ?? Int.max)
            guard end > first else { continue }
            try add(sample, at: start, range: first..<end)
            switch source {
            case .system: systemEnd = end
            case .microphone: microphoneEnd = end
            }
        }
    }

    /// 只把有效采样范围内的声音叠加到环形缓冲区。
    private func add(_ sample: CMSampleBuffer, at start: Int, range: Range<Int>) throws {
        // 限制缓冲区为两秒，不能让异常时间戳覆盖即将编码的声音。
        guard let description = sample.formatDescription else { throw recordingError("无法读取音频格式。") }
        guard range.upperBound <= cursor + frames.count else { throw recordingError("音频缓冲区已满，部分声音可能缺失。") }

        // 系统立体声可能分平面存储，麦克风单声道复制到两侧。读取范围不超过回调生命周期。
        let pcmFormat = AVAudioFormat(cmAudioFormatDescription: description)
        try sample.withAudioBufferList { list, _ in
            guard pcmFormat.sampleRate == Double(Self.sampleRate), pcmFormat.channelCount > 0,
                  let pcm = AVAudioPCMBuffer(pcmFormat: pcmFormat, bufferListNoCopy: list.unsafePointer, deallocator: nil),
                  let channels = pcm.floatChannelData, Int(pcm.frameCapacity) >= sample.numSamples
            else { throw recordingError("无法读取录音设备的音频格式。") }
            let left = channels[0]
            let right = channels[pcmFormat.channelCount > 1 ? 1 : 0]
            let stride = pcm.stride
            for position in range {
                let index = (position - start) * stride
                let slot = position % frames.count
                let mixed = frames[slot] + SIMD2(left[index], right[index]) * gain
                frames[slot] = mixed.clamped(lowerBound: SIMD2(repeating: -1), upperBound: SIMD2(repeating: 1))
            }
        }
    }

    /// 发现长时间没有样本时提醒用户，已有画面和另一音源仍继续写入。
    func warning(finishing: Bool = false) -> String {
        // 检查到达的采样位置，安静的环境仍会产生有效的静音样本。
        let limit = max(finishing ? 1 : 0, cursor - Self.sampleRate * 2)
        if let microphoneEnd, microphoneEnd < limit { return "未收到麦克风数据，请检查默认输入设备和录音权限。" }
        if let systemEnd, systemEnd < limit { return "未收到系统声音数据，请检查播放和录屏权限。" }
        return ""
    }

    /// 写到指定媒体时间，缺少输入的位置保持静音。编码器繁忙时保留待写样本。
    func write(until time: CMTime) throws -> Bool {
        // 每次只取环形缓冲区内连续的一段，时间戳由累计样本数推算。
        let end = Int(time.convertScale(Self.timescale, method: .default).value)
        while cursor < end {
            guard input.isReadyForMoreMediaData else { return false }
            let start = cursor % frames.count
            let count = min(4096, end - cursor, frames.count - start)
            let range = start..<(start + count)
            let size = MemoryLayout<SIMD2<Float>>.stride
            let block = try CMBlockBuffer(length: count * size, flags: .assureMemoryNow)
            try frames[range].withUnsafeBytes { try block.replaceDataBytes(with: $0) }
            let timing = CMSampleTimingInfo(
                duration: CMTime(value: 1, timescale: Self.timescale),
                presentationTimeStamp: CMTime(value: Int64(cursor), timescale: Self.timescale),
                decodeTimeStamp: .invalid
            )
            let sample = try CMSampleBuffer(
                dataBuffer: block,
                formatDescription: format.formatDescription,
                numSamples: count,
                sampleTimings: [timing],
                sampleSizes: [size]
            )

            // 编码器持有独立副本，写入成功后复用这段空间。
            guard input.append(sample) else { throw recordingError("无法写入录屏音轨。") }
            frames.withUnsafeMutableBufferPointer { buffer in
                buffer.baseAddress?.advanced(by: start).update(repeating: .zero, count: count)
            }
            cursor += count
        }
        return true
    }
}

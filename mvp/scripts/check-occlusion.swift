import AVFoundation

/// 输出无法继续核对样片的原因。
func fail(_ reason: String) -> Never {
    // 命令行调用方可区分读取失败和正常输出。
    FileHandle.standardError.write(Data((reason + "\n").utf8))
    exit(1)
}

/// 在自测画面的 NV12 色度平面检查品红遮挡层，并定位底部蓝色方块。
func inspect(_ image: CVPixelBuffer) -> (magenta: Bool, marker: Double?) {
    // 使用实际行跨度，兼容 1 倍或 2 倍屏幕生成的样片。
    guard CVPixelBufferLockBaseAddress(image, .readOnly) == kCVReturnSuccess else {
        fail("无法读取视频帧")
    }
    defer { CVPixelBufferUnlockBaseAddress(image, .readOnly) }
    guard CVPixelBufferGetPlaneCount(image) == 2,
          let base = CVPixelBufferGetBaseAddressOfPlane(image, 1) else { fail("解码格式不符") }
    let width = CVPixelBufferGetWidthOfPlane(image, 1)
    let height = CVPixelBufferGetHeightOfPlane(image, 1)
    let stride = CVPixelBufferGetBytesPerRowOfPlane(image, 1)
    let markerRow = height * 510 / 540

    // 对整帧检查品红色，只沿方块中心线计算蓝色像素的平均横坐标。
    var total = 0
    var count = 0
    for y in 0..<height {
        let row = base.advanced(by: y * stride).assumingMemoryBound(to: UInt8.self)
        for x in 0..<width {
            let cb = row[x * 2]
            let cr = row[x * 2 + 1]
            if cb > 165 && cr > 180 { return (true, nil) }
            if y == markerRow && cb > 167 && cr < 135 {
                total += x * 2
                count += 1
            }
        }
    }
    return (false, count > 2 ? Double(total) / Double(count) : nil)
}

// 只读本地自测文件，不申请屏幕录制权限。
guard CommandLine.arguments.count == 2 else {
    fail("用法  swift -O scripts/check-occlusion.swift <遮挡自测.mp4>")
}
let asset = AVURLAsset(url: URL(fileURLWithPath: CommandLine.arguments[1]))
guard let track = try await asset.loadTracks(withMediaType: .video).first else { fail("找不到视频轨") }
let reader = try AVAssetReader(asset: asset)
let output = AVAssetReaderTrackOutput(track: track, outputSettings: [
    kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange
])
output.alwaysCopiesSampleData = false
guard reader.canAdd(output) else { fail("无法创建视频解码器") }
reader.add(output)
guard reader.startReading() else { fail(reader.error?.localizedDescription ?? "无法开始解码") }

// 用视频时间戳度量遮挡阶段，只在蓝色方块前进时更新最近一次变化时间。
let covered = 3.0..<9.0
var total = 0
var leaked = 0
var missing = 0
var positions = Set<Double>()
var coveredFrames = 0
var lastPosition = -1.0
var lastChange = covered.lowerBound
var longestGap = 0.0
while let sample = output.copyNextSampleBuffer() {
    guard let image = sample.imageBuffer else { fail("解码帧缺少图像") }
    let frame = inspect(image)
    total += 1
    if frame.magenta { leaked += 1 }
    let time = sample.presentationTimeStamp.seconds
    guard covered.contains(time) else { continue }
    coveredFrames += 1
    guard let x = frame.marker else {
        missing += 1
        continue
    }
    positions.insert(x)
    if x > lastPosition {
        longestGap = max(longestGap, time - lastChange)
        lastChange = time
        lastPosition = x
    }
}
guard reader.status == .completed else { fail(reader.error?.localizedDescription ?? "解码未完成") }

// 包含区间两端的停顿，避免把持续静止的画面算成流畅。
longestGap = max(longestGap, covered.upperBound - lastChange)
print("全片 \(total) 帧，含品红遮挡层 \(leaked) 帧")
print("第 3–9 秒共 \(coveredFrames) 帧，蓝块有 \(positions.count) 个位置，缺失 \(missing) 帧")
print(String(format: "蓝块最长未前进时间 %.1f ms", longestGap * 1_000))

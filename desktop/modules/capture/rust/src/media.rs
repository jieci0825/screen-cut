//! Media Foundation 编码与回读，所有 COM 对象都在创建它们的工作线程上释放。
use crate::key_overlay::KeyOverlay;
use crate::mygo::{Media, Request, Stats};
use crate::pointer_overlay::PointerOverlay;
use crate::recorder::{InputTarget, Message, Picture, Progress};
use std::sync::mpsc::{Receiver, RecvTimeoutError};
use std::time::{Duration, Instant};
use windows::core::{Result as WinResult, GUID, HSTRING};
use windows::Win32::Graphics::Imaging::{
    CLSID_WICImagingFactory, GUID_WICPixelFormat32bppBGR, IWICImagingFactory, WICBitmapInterpolationModeFant,
};
use windows::Win32::Media::MediaFoundation::*;
use windows::Win32::System::Com::StructuredStorage::{PropVariantClear, PropVariantToUInt64};
use windows::Win32::System::Com::{
    CoCreateInstance, CoInitializeEx, CoUninitialize, CLSCTX_INPROC_SERVER, COINIT_MULTITHREADED,
};

pub(super) const MAX_EDGE: i64 = 3840;
pub(super) const MAX_PIXELS: i64 = 3840 * 2160;
pub(super) const TICKS_PER_SECOND: i64 = 10_000_000;
const REPORT_INTERVAL: Duration = Duration::from_millis(400);

/// 读取与 WGC 的 SystemRelativeTime 同源的 100 纳秒时钟。
pub(super) fn capture_time() -> i64 {
    // 画面静止时也能精确确定暂停、继续和停止的时间点。
    unsafe { MFGetSystemTime() }
}

struct Runtime;

impl Runtime {
    /// 在独立工作线程启动 COM 和 Media Foundation。
    fn enter() -> WinResult<Self> {
        // 仅成功初始化的资源才有对应的退出操作。
        unsafe {
            CoInitializeEx(None, COINIT_MULTITHREADED).ok()?;
            if let Err(error) = MFStartup(MF_VERSION, MFSTARTUP_FULL) {
                CoUninitialize();
                return Err(error);
            }
        }
        Ok(Self)
    }
}

impl Drop for Runtime {
    /// 按照初始化的逆序释放线程资源。
    fn drop(&mut self) {
        // 读取器或写入器已在此之前释放。
        unsafe {
            let _ = MFShutdown();
            CoUninitialize();
        }
    }
}

/// 从首条视频轨和容器元数据读取封装后的真实尺寸与时长。
pub fn inspect(path: &str) -> WinResult<Media> {
    // 源读取器遇到缺失的视频轨会返回错误。
    let _runtime = Runtime::enter()?;
    unsafe {
        let reader = MFCreateSourceReaderFromURL(&HSTRING::from(path), None)?;
        let video = reader.GetCurrentMediaType(MF_SOURCE_READER_FIRST_VIDEO_STREAM.0 as u32)?;
        let size = video.GetUINT64(&MF_MT_FRAME_SIZE)?;
        let mut duration = reader.GetPresentationAttribute(
            MF_SOURCE_READER_MEDIASOURCE.0 as u32,
            &MF_PD_DURATION,
        )?;
        let ticks = PropVariantToUInt64(&duration);
        PropVariantClear(&mut duration)?;
        Ok(Media {
            width: (size >> 32) as i64,
            height: (size as u32).into(),
            duration_us: (ticks? / 10) as i64,
            has_audio: reader.GetCurrentMediaType(MF_SOURCE_READER_FIRST_AUDIO_STREAM.0 as u32).is_ok(),
        })
    }
}

struct Sink {
    writer: IMFSinkWriter,
    imaging: Option<IWICImagingFactory>,
    stream: u32,
    width: u32,
    height: u32,
    frame_ticks: i64,
    duration_limit: i64,
}

/// 按裁剪后的首帧计算固定画布，竖屏和横屏共用长短边约束。
fn output_size(picture: &Picture, resolution: &str) -> Result<(u32, u32), String> {
    // 原画不接受隐式缩小，设备上限适用于实际收到的像素。
    let width = f64::from(picture.width);
    let height = f64::from(picture.height);
    let (long, short) = (width.max(height), width.min(height));
    let scale = match resolution {
        "720p" => (1280.0 / long).min(720.0 / short),
        "1080p" => (1920.0 / long).min(1080.0 / short),
        "1440p" => (2560.0 / long).min(1440.0 / short),
        "original" => 1.0,
        _ => return Err("请重新选择录制画质。".into()),
    };

    // 不放大小画面，补齐奇数边后再次核对实际尺寸。
    if scale >= 1.0 {
        let padded_width = (picture.width + 1) & !1;
        let padded_height = (picture.height + 1) & !1;
        if i64::from(padded_width.max(padded_height)) > MAX_EDGE
            || i64::from(padded_width) * i64::from(padded_height) > MAX_PIXELS
        {
            return Err("当前范围无法使用原画，请改选超清或缩小录制范围。".into());
        }
        return Ok((padded_width, padded_height));
    }

    // 等比缩小后消除边界浮点误差，向下对齐到偶数。
    let w = (width * scale + 1e-7) as u32 & !1;
    let h = (height * scale + 1e-7) as u32 & !1;
    Ok((w.max(2), h.max(2)))
}

/// 创建等比例像素、逐行扫描的视频格式，分辨率和帧率按 MF 的高低位约定打包。
fn video_type(format: &GUID, width: u32, height: u32, frame_rate: u32) -> WinResult<IMFMediaType> {
    // BGRA 输入和 H.264 输出共用同一固定画布。
    unsafe {
        let media = MFCreateMediaType()?;
        media.SetGUID(&MF_MT_MAJOR_TYPE, &MFMediaType_Video)?;
        media.SetGUID(&MF_MT_SUBTYPE, format)?;
        media.SetUINT32(&MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive.0 as u32)?;
        media.SetUINT64(&MF_MT_FRAME_SIZE, (u64::from(width) << 32) | u64::from(height))?;
        media.SetUINT64(&MF_MT_FRAME_RATE, (u64::from(frame_rate) << 32) | 1)?;
        media.SetUINT64(&MF_MT_PIXEL_ASPECT_RATIO, (1 << 32) | 1)?;
        Ok(media)
    }
}

/// 根据实际输出像素和录制帧率计算 H.264 目标平均码率。
fn video_bitrate(request: &Request, pixels: u64) -> u32 {
    // 与剪辑导出共用 30 FPS 基准，小选区按像素数降低上限。
    let bitrate_1080p = (pixels * 7).min(8_000_000);
    let base = match request.resolution.as_str() {
        "720p" => bitrate_1080p.min(5_000_000),
        "1080p" => bitrate_1080p,
        // 超清和原画都按每像素每帧 0.15 bit 计算，以高清档码率保底。
        _ => bitrate_1080p.max(pixels * 9 / 2),
    };

    // 所有档位在 60 FPS 下增加一半码率，并保留小选区的录制下限。
    let bitrate = if request.frame_rate == 60 { base * 3 / 2 } else { base };
    bitrate.max(350_000) as u32
}

impl Sink {
    /// 按本次选择建立视频轨，使用固定的帧率、画布和时长上限。
    fn open(request: &Request, width: u32, height: u32) -> WinResult<Self> {
        // 以实际编码尺寸计算视频预算，定时关闭时允许持续写入。
        let frame_rate = request.frame_rate as u32;
        let bitrate = video_bitrate(request, u64::from(width) * u64::from(height));
        let duration_limit = if request.duration_seconds > 0 {
            request.duration_seconds * TICKS_PER_SECOND
        } else {
            i64::MAX
        };

        // 允许系统选择硬件转换器，正行距表示画面由上向下排列。
        unsafe {
            // 仅在缩小录制档位使用系统图像组件，初始化失败时仍能录制。
            let imaging = if request.resolution == "original" {
                None
            } else {
                CoCreateInstance(&CLSID_WICImagingFactory, None, CLSCTX_INPROC_SERVER).ok()
            };
            let mut attributes = None;
            MFCreateAttributes(&mut attributes, 1)?;
            if let Some(attrs) = &attributes {
                attrs.SetUINT32(&MF_READWRITE_ENABLE_HARDWARE_TRANSFORMS, 1)?;
            }
            let writer = MFCreateSinkWriterFromURL(&HSTRING::from(request.path.as_str()), None, attributes.as_ref())?;
            let output = video_type(&MFVideoFormat_H264, width, height, frame_rate)?;
            output.SetUINT32(&MF_MT_AVG_BITRATE, bitrate)?;
            let stream = writer.AddStream(&output)?;
            let input = video_type(&MFVideoFormat_RGB32, width, height, frame_rate)?;
            input.SetUINT32(&MF_MT_DEFAULT_STRIDE, width * 4)?;
            writer.SetInputMediaType(stream, &input, None)?;
            writer.BeginWriting()?;
            Ok(Self {
                writer,
                imaging,
                stream,
                width,
                height,
                frame_ticks: TICKS_PER_SECOND / request.frame_rate,
                duration_limit,
            })
        }
    }

    /// 用覆盖区域内的像素加权缩小画面，避免跳过文字的细笔画。
    fn downscale(
        &self,
        imaging: &IWICImagingFactory,
        picture: &Picture,
        width: u32,
        height: u32,
        output: &mut [u8],
    ) -> WinResult<()> {
        // 采集和编码都使用连续的四字节像素，按 RGB32 处理时忽略透明通道。
        unsafe {
            let bitmap = imaging.CreateBitmapFromMemory(
                picture.width,
                picture.height,
                &GUID_WICPixelFormat32bppBGR,
                picture.width * 4,
                &picture.pixels,
            )?;
            // WIC 缩放器只能初始化一次，每帧复用工厂并直接写入目标画布。
            let scaler = imaging.CreateBitmapScaler()?;
            scaler.Initialize(&bitmap, width, height, WICBitmapInterpolationModeFant)?;
            scaler.CopyPixels(std::ptr::null(), self.width * 4, output)
        }
    }

    /// 保持编码尺寸固定，窗口缩放后将新画面居中适配到原画布。
    fn fit(&self, picture: Picture) -> Vec<u8> {
        // 常见尺寸直接交给编码器，奇数尺寸逐行复制即可。
        let (width, height) = (self.width as usize, self.height as usize);
        let (src_w, src_h) = (picture.width as usize, picture.height as usize);
        if (width, height) == (src_w, src_h) {
            return picture.pixels;
        }
        let mut output = vec![0; width * height * 4];
        if (src_w..=src_w + 1).contains(&width) && (src_h..=src_h + 1).contains(&height) {
            let bytes = src_w * 4;
            for (src, dst) in picture.pixels.chunks_exact(src_w * 4).zip(output.chunks_exact_mut(width * 4)) {
                dst[..bytes].copy_from_slice(&src[..bytes]);
            }
            return output;
        }

        // 降低分辨率或窗口改变尺寸时按比例重采样，空白区域保留黑色。
        let scale = (width as f64 / src_w as f64).min(height as f64 / src_h as f64);
        let draw_w = ((src_w as f64 * scale).round() as usize).clamp(1, width);
        let draw_h = ((src_h as f64 * scale).round() as usize).clamp(1, height);
        let left = (width - draw_w) / 2;
        let top = (height - draw_h) / 2;
        if let Some(imaging) = self.imaging.as_ref().filter(|_| scale < 1.0) {
            let dst = &mut output[(top * width + left) * 4..];
            if self.downscale(imaging, &picture, draw_w as u32, draw_h as u32, dst).is_ok() {
                return output;
            }
        }

        // 原画模式下调整窗口大小或系统缩放不可用时，沿用原有的逐点采样。
        for y in 0..draw_h {
            let row = y * src_h / draw_h * src_w;
            for x in 0..draw_w {
                let src = (row + x * src_w / draw_w) * 4;
                let dst = ((top + y) * width + left + x) * 4;
                output[dst..dst + 4].copy_from_slice(&picture.pixels[src..src + 4]);
            }
        }
        output
    }

    /// 提交一张独立的 BGRA 样本，所有时间均使用 100 纳秒单位。
    fn write(
        &self,
        pixels: &[u8],
        timestamp: i64,
        pointer: Option<&mut PointerOverlay>,
        keys: Option<&mut KeyOverlay>,
    ) -> WinResult<()> {
        // 目标缓冲区按源长度创建，只在 Lock 与 Unlock 之间访问裸指针。
        unsafe {
            let buffer = MFCreateMemoryBuffer(pixels.len() as u32)?;
            let mut dest = std::ptr::null_mut();
            buffer.Lock(&mut dest, None, None)?;
            std::ptr::copy_nonoverlapping(pixels.as_ptr(), dest, pixels.len());
            // 先画鼠标再画键帽，静止帧和尾帧都可重新使用干净的底图。
            let frame = std::slice::from_raw_parts_mut(dest, pixels.len());
            if let Some(pointer) = pointer {
                pointer.blend(frame, self.width, self.height);
            }
            if let Some(keys) = keys {
                keys.blend(frame);
                keys.dirty = false;
            }
            buffer.Unlock()?;
            buffer.SetCurrentLength(pixels.len() as u32)?;
            let sample = MFCreateSample()?;
            sample.AddBuffer(&buffer)?;
            sample.SetSampleTime(timestamp)?;
            sample.SetSampleDuration(self.frame_ticks.min(self.duration_limit - timestamp))?;
            self.writer.WriteSample(self.stream, &sample)
        }
    }
}

/// 以首帧为零点编码，静止时按需更新输入效果，停止时补一张尾帧。
pub fn encode(
    request: &Request,
    receiver: Receiver<Message>,
    progress: &Progress,
    target: InputTarget,
) -> Result<Stats, String> {
    // 没有任何画面时不创建空 MP4。
    let Ok(Message::Frame(first)) = receiver.recv() else {
        return Err("没有收到画面，请检查录制目标是否可用".into());
    };
    let _runtime = Runtime::enter().map_err(|e| e.to_string())?;
    let (width, height) = output_size(&first, &request.resolution)?;
    let sink = Sink::open(request, width, height)
        .map_err(|e| format!("无法初始化视频编码器，请检查保存位置或降低画质、帧率。{e}"))?;
    let mut origin = first.timestamp;
    let mut resumed_at = origin;
    let mut paused_at = None;
    let mut last = sink.fit(first);
    let mut pts = 0;
    let mut submitted = 0;
    // 采集流隐藏了放大指针，首帧就需要补上它，并记住当前鼠标键状态。
    let mut pointer = PointerOverlay::new(request);
    if let Some(mouse) = pointer.as_mut().filter(|_| progress.accepts_input()) {
        mouse.update(target, width, height);
    }
    sink.write(&last, pts, pointer.as_mut(), None).map_err(|e| e.to_string())?;
    let mut keys = progress.show_keys().then(KeyOverlay::default);
    let mut stats = Stats {
        frames: 1,
        elapsed_us: (capture_time() - origin).clamp(0, sink.duration_limit) / 10,
        ..Default::default()
    };
    progress.report(stats.clone(), String::new());

    // 按 WGC 的真实帧间隔写入。即使画面不动，进度也会按单调时钟推进。
    let mut report_at = Instant::now() + REPORT_INTERVAL;
    let end = loop {
        // 暂停期间只等控制命令，不轮询鼠标、按键或写入静止补帧。
        let mut wait = report_at.saturating_duration_since(Instant::now());
        if pointer.is_some() || (keys.is_some() && progress.show_keys()) {
            wait = wait.min(Duration::from_millis(8));
        }
        let message = if paused_at.is_some() {
            receiver.recv().map_err(|_| RecvTimeoutError::Disconnected)
        } else {
            receiver.recv_timeout(wait)
        };
        if paused_at.is_none() && progress.accepts_input() {
            if let Some(mouse) = &mut pointer {
                mouse.update(target, width, height);
            }
            if let Some(overlay) = &mut keys {
                if progress.show_keys() && overlay.update(target, width, height, &request.effects).is_err() {
                    progress.keys_failed(stats.clone());
                    keys = None;
                }
            }
        }
        match message {
            Ok(Message::Frame(frame)) => {
                // 已经进入队列的画面以及恢复后迟到的旧画面都要按采集时间过滤。
                if paused_at.is_some() || frame.timestamp < resumed_at {
                    continue;
                }
                let next = frame.timestamp - origin;
                // 收到宿主停止命令前，丢弃跨过定时终点的在途画面。
                if next.max(submitted + 1) >= sink.duration_limit {
                    continue;
                }
                last = sink.fit(frame);
                submitted = next.max(submitted + 1);
                sink.write(&last, submitted, pointer.as_mut(), keys.as_mut()).map_err(|e| e.to_string())?;
                stats.max_gap_us = stats.max_gap_us.max((next - pts) / 10);
                stats.frames += 1;
                pts = next;
            }
            Ok(Message::SetPaused(paused, reply)) => {
                // 以暂停时的媒体进度接续下一段，前面的停顿已经包含在零点偏移中。
                let now = capture_time();
                let elapsed = (paused_at.unwrap_or(now) - origin).min(sink.duration_limit);
                if paused && paused_at.is_none() {
                    paused_at = Some(now);
                    if let Some(mouse) = &mut pointer {
                        mouse.clear();
                    }
                    if let Some(overlay) = &mut keys {
                        overlay.clear();
                    }
                } else if !paused && paused_at.is_some() {
                    origin = now - elapsed;
                    resumed_at = now;
                    paused_at = None;
                }
                stats.elapsed_us = elapsed / 10;
                let _ = reply.send(stats.clone());
                report_at = Instant::now() + REPORT_INTERVAL;
            }
            Ok(Message::Stop(time)) => break time,
            Err(RecvTimeoutError::Disconnected) => break capture_time(),
            Err(RecvTimeoutError::Timeout) => {
                // 给在途的窗口画面留一帧时间，输入效果补帧不计入源窗口的更新统计。
                let next = (capture_time() - origin).min(sink.duration_limit) - sink.frame_ticks;
                let dirty = pointer.as_ref().is_some_and(PointerOverlay::needs_frame)
                    || keys.as_ref().is_some_and(|overlay| overlay.dirty);
                if next >= submitted + sink.frame_ticks && dirty {
                    sink.write(&last, next, pointer.as_mut(), keys.as_mut()).map_err(|e| e.to_string())?;
                    submitted = next;
                }
            }
        }
        if paused_at.is_none() && Instant::now() >= report_at {
            stats.elapsed_us = (capture_time() - origin).min(sink.duration_limit) / 10;
            progress.report(stats.clone(), String::new());
            report_at = Instant::now() + REPORT_INTERVAL;
        }
    };

    // 保留最后一张静止画面的显示区间，等待封装完成再交还路径。
    let duration = (paused_at.unwrap_or(end) - origin)
        .max(submitted + sink.frame_ticks)
        .min(sink.duration_limit);
    if duration - submitted > sink.frame_ticks {
        sink.write(&last, duration - sink.frame_ticks, pointer.as_mut(), keys.as_mut()).map_err(|e| e.to_string())?;
    }
    unsafe { sink.writer.Finalize() }.map_err(|e| e.to_string())?;
    stats.elapsed_us = duration / 10;
    Ok(stats)
}

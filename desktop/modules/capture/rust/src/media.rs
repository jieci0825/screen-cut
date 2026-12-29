//! Media Foundation 编码与回读，所有 COM 对象都在创建它们的工作线程上释放。
use crate::key_overlay::{KeyOverlay, KeyTarget};
use crate::mygo::{Media, Stats};
use crate::recorder::{Message, Picture, Progress};
use std::sync::mpsc::{Receiver, RecvTimeoutError};
use std::time::{Duration, Instant};
use windows::core::{Result as WinResult, GUID, HSTRING};
use windows::Win32::Media::MediaFoundation::*;
use windows::Win32::System::Com::StructuredStorage::{PropVariantClear, PropVariantToUInt64};
use windows::Win32::System::Com::{CoInitializeEx, CoUninitialize, COINIT_MULTITHREADED};

const FRAME_TICKS: i64 = 10_000_000 / 30;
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
    stream: u32,
    width: u32,
    height: u32,
}

/// 创建等比例像素、逐行扫描的视频格式，分辨率和帧率按 MF 的高低位约定打包。
fn video_type(format: &GUID, width: u32, height: u32) -> WinResult<IMFMediaType> {
    // BGRA 输入和 H.264 输出共用同一固定画布。
    unsafe {
        let media = MFCreateMediaType()?;
        media.SetGUID(&MF_MT_MAJOR_TYPE, &MFMediaType_Video)?;
        media.SetGUID(&MF_MT_SUBTYPE, format)?;
        media.SetUINT32(&MF_MT_INTERLACE_MODE, MFVideoInterlace_Progressive.0 as u32)?;
        media.SetUINT64(&MF_MT_FRAME_SIZE, (u64::from(width) << 32) | u64::from(height))?;
        media.SetUINT64(&MF_MT_FRAME_RATE, (30 << 32) | 1)?;
        media.SetUINT64(&MF_MT_PIXEL_ASPECT_RATIO, (1 << 32) | 1)?;
        Ok(media)
    }
}

impl Sink {
    /// 按首帧像素尺寸建立一个无音轨的 H.264 MP4。
    fn open(path: &str, picture: &Picture) -> WinResult<Self> {
        // 奇数尺寸只在右侧或底部补一个像素，超大窗口等比缩小。
        let scale = (3840.0 / f64::from(picture.width.max(picture.height)))
            .min((8_294_400.0 / (f64::from(picture.width) * f64::from(picture.height))).sqrt())
            .min(1.0);
        let width = ((f64::from(picture.width) * scale).ceil() as u32 + 1) & !1;
        let height = ((f64::from(picture.height) * scale).ceil() as u32 + 1) & !1;

        // 允许系统选择硬件转换器，正行距表示画面由上向下排列。
        unsafe {
            let mut attributes = None;
            MFCreateAttributes(&mut attributes, 1)?;
            if let Some(attrs) = &attributes {
                attrs.SetUINT32(&MF_READWRITE_ENABLE_HARDWARE_TRANSFORMS, 1)?;
            }
            let writer = MFCreateSinkWriterFromURL(&HSTRING::from(path), None, attributes.as_ref())?;
            let output = video_type(&MFVideoFormat_H264, width, height)?;
            output.SetUINT32(&MF_MT_AVG_BITRATE, (width * height * 132 / 100).max(350_000))?;
            let stream = writer.AddStream(&output)?;
            let input = video_type(&MFVideoFormat_RGB32, width, height)?;
            input.SetUINT32(&MF_MT_DEFAULT_STRIDE, width * 4)?;
            writer.SetInputMediaType(stream, &input, None)?;
            writer.BeginWriting()?;
            Ok(Self {
                writer,
                stream,
                width,
                height,
            })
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
        if src_w.abs_diff(width) <= 1 && src_h.abs_diff(height) <= 1 {
            let bytes = src_w.min(width) * 4;
            for (src, dst) in picture.pixels.chunks_exact(src_w * 4).zip(output.chunks_exact_mut(width * 4)) {
                dst[..bytes].copy_from_slice(&src[..bytes]);
            }
            return output;
        }

        // 只在来源实际改变尺寸时按比例重采样，空白区域保留黑色。
        let scale = (width as f64 / src_w as f64).min(height as f64 / src_h as f64);
        let draw_w = (src_w as f64 * scale) as usize;
        let draw_h = (src_h as f64 * scale) as usize;
        let left = (width - draw_w) / 2;
        let top = (height - draw_h) / 2;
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
    fn write(&self, pixels: &[u8], timestamp: i64, keys: Option<&mut KeyOverlay>) -> WinResult<()> {
        // 目标缓冲区按源长度创建，只在 Lock 与 Unlock 之间访问裸指针。
        unsafe {
            let buffer = MFCreateMemoryBuffer(pixels.len() as u32)?;
            let mut dest = std::ptr::null_mut();
            buffer.Lock(&mut dest, None, None)?;
            std::ptr::copy_nonoverlapping(pixels.as_ptr(), dest, pixels.len());
            // 在独立的编码缓冲区绘制，静止帧和尾帧都可重新使用干净的底图。
            if let Some(keys) = keys {
                keys.blend(std::slice::from_raw_parts_mut(dest, pixels.len()));
                keys.dirty = false;
            }
            buffer.Unlock()?;
            buffer.SetCurrentLength(pixels.len() as u32)?;
            let sample = MFCreateSample()?;
            sample.AddBuffer(&buffer)?;
            sample.SetSampleTime(timestamp)?;
            sample.SetSampleDuration(FRAME_TICKS)?;
            self.writer.WriteSample(self.stream, &sample)
        }
    }
}

/// 以首帧为零点编码，静止时按需更新键帽，停止时补一张尾帧。
pub fn encode(path: &str, receiver: Receiver<Message>, progress: &Progress, target: KeyTarget) -> Result<Stats, String> {
    // 没有任何画面时不创建空 MP4。
    let Ok(Message::Frame(first)) = receiver.recv() else {
        return Err("没有收到画面，请检查录制目标是否可用".into());
    };
    let _runtime = Runtime::enter().map_err(|e| e.to_string())?;
    let sink = Sink::open(path, &first).map_err(|e| e.to_string())?;
    let mut origin = first.timestamp;
    let mut resumed_at = origin;
    let mut paused_at = None;
    let mut last = sink.fit(first);
    let mut pts = 0;
    let mut submitted = 0;
    sink.write(&last, pts, None).map_err(|e| e.to_string())?;
    let mut keys = progress.show_keys().then(KeyOverlay::default);
    let mut stats = Stats {
        frames: 1,
        ..Default::default()
    };
    progress.report(stats.clone(), String::new());

    // 按 WGC 的真实帧间隔写入。即使画面不动，进度也会按单调时钟推进。
    let mut report_at = Instant::now() + REPORT_INTERVAL;
    let end = loop {
        // 暂停期间只等控制命令，不轮询按键或写入静止补帧。
        let mut wait = report_at.saturating_duration_since(Instant::now());
        if keys.is_some() && progress.show_keys() {
            wait = wait.min(Duration::from_millis(8));
        }
        let message = if paused_at.is_some() {
            receiver.recv().map_err(|_| RecvTimeoutError::Disconnected)
        } else {
            receiver.recv_timeout(wait)
        };
        if let Some(overlay) = keys.as_mut().filter(|_| paused_at.is_none()) {
            if progress.show_keys() && overlay.update(target, sink.width, sink.height).is_err() {
                progress.keys_failed(stats.clone());
                keys = None;
            }
        }
        match message {
            Ok(Message::Frame(frame)) => {
                // 已经进入队列的画面以及恢复后迟到的旧画面都要按采集时间过滤。
                if paused_at.is_some() || frame.timestamp < resumed_at {
                    continue;
                }
                let next = frame.timestamp - origin;
                last = sink.fit(frame);
                submitted = next.max(submitted + 1);
                sink.write(&last, submitted, keys.as_mut()).map_err(|e| e.to_string())?;
                stats.max_gap_us = stats.max_gap_us.max((next - pts) / 10);
                stats.frames += 1;
                pts = next;
            }
            Ok(Message::SetPaused(paused, reply)) => {
                // 以暂停时的媒体进度接续下一段，前面的停顿已经包含在零点偏移中。
                let now = capture_time();
                let elapsed = paused_at.unwrap_or(now) - origin;
                if paused && paused_at.is_none() {
                    paused_at = Some(now);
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
                // 给在途的窗口画面留一帧时间，键帽补帧不计入源窗口的更新统计。
                let next = capture_time() - origin - FRAME_TICKS;
                if next >= submitted + FRAME_TICKS && keys.as_ref().is_some_and(|overlay| overlay.dirty) {
                    sink.write(&last, next, keys.as_mut()).map_err(|e| e.to_string())?;
                    submitted = next;
                }
            }
        }
        if paused_at.is_none() && Instant::now() >= report_at {
            stats.elapsed_us = (capture_time() - origin) / 10;
            progress.report(stats.clone(), String::new());
            report_at = Instant::now() + REPORT_INTERVAL;
        }
    };

    // 保留最后一张静止画面的显示区间，等待封装完成再交还路径。
    let duration = (paused_at.unwrap_or(end) - origin).max(submitted + FRAME_TICKS);
    if duration - submitted > FRAME_TICKS {
        sink.write(&last, duration - FRAME_TICKS, keys.as_mut()).map_err(|e| e.to_string())?;
    }
    unsafe { sink.writer.Finalize() }.map_err(|e| e.to_string())?;
    stats.elapsed_us = duration / 10;
    Ok(stats)
}

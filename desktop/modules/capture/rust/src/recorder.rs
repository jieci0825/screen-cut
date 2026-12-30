//! Windows Graphics Capture 在读取像素前按需裁剪，只将选定范围交给编码器。
use crate::media;
use crate::mygo::{Error, Region, Request, Stats, Update};
use crate::{Notify, Target};
use std::sync::atomic::{AtomicBool, AtomicI64, Ordering};
use std::sync::mpsc::{sync_channel, SyncSender, TrySendError};
use std::sync::Arc;
use std::thread::{self, JoinHandle};
use windows::Win32::Foundation::RECT;
use windows_capture::capture::{CaptureControl, Context, GraphicsCaptureApiHandler};
use windows_capture::frame::Frame;
use windows_capture::graphics_capture_api::{GraphicsCaptureApi, InternalCaptureControl};
use windows_capture::settings::{
    ColorFormat, CursorCaptureSettings, DirtyRegionSettings, DrawBorderSettings,
    MinimumUpdateIntervalSettings, SecondaryWindowSettings, Settings,
};
use windows_capture::window::Window;

/// 鼠标和按键共用实际窗口身份或裁剪后的桌面范围。
#[derive(Clone, Copy)]
pub enum InputTarget {
    Window(Window, u32),
    Area(RECT),
}

pub struct Recording {
    pub id: String,
    progress: Progress,
    control: CaptureControl<Handler, String>,
    queue: SyncSender<Message>,
    writer: JoinHandle<Result<Stats, String>>,
}

pub enum Message {
    Frame(Picture),
    SetPaused(bool, SyncSender<Stats>),
    Stop(i64),
}

pub struct Picture {
    pub timestamp: i64,
    pub width: u32,
    pub height: u32,
    pub pixels: Vec<u8>,
}

#[derive(Clone)]
pub struct Progress {
    session_id: String,
    notify: Notify,
    dropped: Arc<AtomicI64>,
    show_keys: Arc<AtomicBool>,
    paused: Arc<AtomicBool>,
}

impl Progress {
    /// 停止或目标关闭后，排空采集线程期间不再读取鼠标。
    pub fn accepts_input(&self) -> bool {
        // 与采集线程共用暂停标记，正常暂停期间编码线程还会挂起等待。
        !self.paused.load(Ordering::Acquire)
    }

    /// 收到停止请求后，即使采集线程仍在排空，也不再刷新按键。
    pub fn show_keys(&self) -> bool {
        // 只读取本次录制启动时的选择和停止状态。
        self.show_keys.load(Ordering::Acquire)
    }

    /// 按键绘制失败时保留视频，并停止读取按键。
    pub fn keys_failed(&self, stats: Stats) {
        // 只发送一次警告，不随进度通知发送输入内容。
        self.show_keys.store(false, Ordering::Release);
        (self.notify)(Update {
            session_id: self.session_id.clone(),
            stats,
            interruption: String::new(),
            warning: "按键显示已中断，画面继续录制。".into(),
        });
    }

    /// 只将合并的进度和中断原因送到宿主。
    pub fn report(&self, mut stats: Stats, interruption: String) {
        // 背压发生在捕获线程，统计以写入器成功接收的帧为准。
        stats.dropped = self.dropped.load(Ordering::Relaxed);
        (self.notify)(Update {
            session_id: self.session_id.clone(),
            stats,
            interruption,
            warning: String::new(),
        });
    }
}

impl Recording {
    /// 固定本次录制的输入显示范围，画面队列最多容纳三帧。
    pub(super) fn start(target: Target, request: Request, notify: Notify) -> Result<Self, Error> {
        // 裁剪坐标相对于显示器，判断前台窗口是否在录制范围内则使用桌面坐标。
        let region = (request.mode == "region").then_some(request.region.clone());
        let (input_target, display_size) = match target {
            Target::Window(window, pid) => (InputTarget::Window(window, pid), None),
            Target::Display(_, mut rect) => {
                let size = ((rect.right - rect.left) as u32, (rect.bottom - rect.top) as u32);
                if let Some(r) = &region {
                    rect.left += r.x as i32;
                    rect.top += r.y as i32;
                    rect.right = rect.left + r.width as i32;
                    rect.bottom = rect.top + r.height as i32;
                }
                (InputTarget::Area(rect), Some(size))
            }
        };

        // 默认捕获设置兼容不支持自定义帧间隔的 Windows 版本。
        let (queue, receiver) = sync_channel(3);
        let progress = Progress {
            session_id: request.session_id.clone(),
            notify,
            dropped: Arc::new(AtomicI64::new(0)),
            show_keys: Arc::new(AtomicBool::new(request.show_keys)),
            paused: Arc::new(AtomicBool::new(false)),
        };
        // 放大时关闭 WGC 自带的指针，避免在视频中出现两枚光标。
        let cursor = if request.hide_cursor || request.effects.pointer_size > 100 {
            CursorCaptureSettings::WithoutCursor
        } else if GraphicsCaptureApi::is_cursor_settings_supported().unwrap_or(false) {
            CursorCaptureSettings::WithCursor
        } else {
            CursorCaptureSettings::Default
        };
        // 入队频率与写入器的帧时长采用同一档位，旧版系统也能在复制像素前限速。
        let frame_ticks = media::TICKS_PER_SECOND / request.frame_rate;
        let settings = Settings::new(
            target,
            cursor,
            DrawBorderSettings::Default,
            SecondaryWindowSettings::Default,
            MinimumUpdateIntervalSettings::Default,
            DirtyRegionSettings::Default,
            ColorFormat::Bgra8,
            (queue.clone(), progress.clone(), display_size, region, frame_ticks),
        );
        let control = Handler::start_free_threaded(settings).map_err(Error::other)?;

        // 首帧到达后才确定实际编码尺寸，写入失败立即通知 Go 请求收尾。
        let status = progress.clone();
        let writer = thread::spawn(move || {
            let result = media::encode(&request, receiver, &status, input_target);
            if let Err(message) = &result {
                status.report(Stats::default(), message.clone());
            }
            result.map(|mut stats| {
                stats.dropped = status.dropped.load(Ordering::Relaxed);
                stats
            })
        });
        Ok(Self {
            id: progress.session_id.clone(),
            progress,
            control,
            queue,
            writer,
        })
    }

    /// 等待编码线程按画面顺序切换时间轴，再把准确的进度交给宿主。
    pub fn set_paused(&self, paused: bool) -> Result<Stats, Error> {
        // 控制消息不能像超额画面一样被丢弃，编码线程退出会自动断开应答。
        let (reply, result) = sync_channel(1);
        self.queue.send(Message::SetPaused(paused, reply)).map_err(|_| Error::Closed)?;
        let mut stats = result.recv().map_err(|_| Error::Closed)?;
        self.progress.paused.store(paused, Ordering::Release);
        stats.dropped = self.progress.dropped.load(Ordering::Relaxed);
        Ok(stats)
    }

    /// 停止采集后将结束时刻排在已接收帧之后，并等待写入器。
    pub fn finish(self) -> Result<Stats, Error> {
        // 系统已关闭窗口时仍要等待文件索引写完。
        let end = media::capture_time();
        self.progress.paused.store(true, Ordering::Release);
        self.progress.show_keys.store(false, Ordering::Release);
        if let Err(error) = self.control.stop() {
            self.progress.report(Stats::default(), error.to_string());
        }
        let _ = self.queue.send(Message::Stop(end));
        self.writer
            .join()
            .map_err(|_| Error::other("编码线程异常退出"))?
            .map_err(Error::other)
    }
}

struct Handler {
    queue: SyncSender<Message>,
    progress: Progress,
    next_frame: Option<i64>,
    frame_ticks: i64,
    display_size: Option<(u32, u32)>,
    region: Option<Region>,
}

impl Handler {
    /// 过滤超出所选帧率的画面，并在系统释放纹理前取得独立像素副本。
    fn enqueue(&mut self, frame: &mut Frame) -> Result<(), String> {
        // SystemRelativeTime 的单位为 100 纳秒，留出一毫秒的帧时钟抖动余量。
        let timestamp = frame.timestamp().map_err(|e| e.to_string())?.Duration;
        let next = self.next_frame.unwrap_or(timestamp);
        if timestamp + 10_000 < next {
            return Ok(());
        }
        self.next_frame = Some(next.max(timestamp) + self.frame_ticks);
        let (width, height) = (frame.width(), frame.height());
        if width == 0 || height == 0 {
            return Ok(());
        }

        // 屏幕配置变化后停止写入，防止沿用错误的坐标或扩大截图范围。
        if self.display_size.is_some_and(|size| size != (width, height)) {
            return Err("显示器尺寸已改变，录制已停止".into());
        }
        // 暂停时仍能发现目标失效，但不再读取纹理或争用写入队列。
        if self.progress.paused.load(Ordering::Acquire) {
            self.next_frame = None;
            return Ok(());
        }
        let mut buffer = if let Some(r) = &self.region {
            frame.buffer_crop(r.x as u32, r.y as u32, (r.x + r.width) as u32, (r.y + r.height) as u32)
        } else {
            frame.buffer()
        }.map_err(|e| e.to_string())?;
        let (width, height) = (buffer.width(), buffer.height());
        let pixels = if buffer.has_padding() {
            let mut pixels = Vec::new();
            buffer.as_nopadding_buffer(&mut pixels);
            pixels
        } else {
            buffer.as_raw_buffer().to_vec()
        };
        let picture = Picture {
            timestamp,
            width,
            height,
            pixels,
        };

        // 编码器忙时保留时间戳间隔，禁止阻塞系统帧回调。
        if let Err(TrySendError::Full(_)) = self.queue.try_send(Message::Frame(picture)) {
            self.progress.dropped.fetch_add(1, Ordering::Relaxed);
        }
        Ok(())
    }
}

impl GraphicsCaptureApiHandler for Handler {
    type Flags = (SyncSender<Message>, Progress, Option<(u32, u32)>, Option<Region>, i64);
    type Error = String;

    /// 绑定本次会话独立的投递端。
    fn new(ctx: Context<Self::Flags>) -> Result<Self, Self::Error> {
        // 由系统捕获线程创建回调对象。
        Ok(Self {
            queue: ctx.flags.0,
            progress: ctx.flags.1,
            next_frame: None,
            frame_ticks: ctx.flags.4,
            display_size: ctx.flags.2,
            region: ctx.flags.3,
        })
    }

    /// 捕获失败只通知宿主，收尾由 Go 串行触发。
    fn on_frame_arrived(&mut self, frame: &mut Frame, control: InternalCaptureControl) -> Result<(), String> {
        // 无法再读取系统纹理时立即停止输入。
        if let Err(reason) = self.enqueue(frame) {
            self.progress.report(Stats::default(), reason);
            control.stop();
        }
        Ok(())
    }

    /// 目标关闭后允许编码器保留已经收到的内容。
    fn on_closed(&mut self) -> Result<(), String> {
        // 消失的目标不得替换为其他窗口。
        self.progress.paused.store(true, Ordering::Release);
        self.progress.show_keys.store(false, Ordering::Release);
        self.progress.report(Stats::default(), "录制目标已关闭或断开".into());
        Ok(())
    }
}

//! Windows 窗口、显示器与选区录制。采集目标和像素留在原生端。
mod key_overlay;
mod media;
mod mygo;
mod pointer_overlay;
mod recorder;

use mygo::{closer, Catalog, Closer, Context, Display, Engine, Error, Media, Request, Source, Stats, Update};
use recorder::Recording;
use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use windows::core::GUID;
use windows::Win32::Foundation::{HWND, RECT};
use windows::Win32::Graphics::Gdi::{GetMonitorInfoW, HMONITOR, MONITORINFO};
use windows::Win32::UI::WindowsAndMessaging::IsIconic;
use windows_capture::graphics_capture_api::GraphicsCaptureApi;
use windows_capture::monitor::Monitor;
use windows_capture::settings::GraphicsCaptureItemType;
use windows_capture::window::Window;

type Notify = Arc<dyn Fn(Update) + Send + Sync>;

#[derive(Clone, Copy)]
enum Target {
    Window(Window, u32),
    Display(Monitor, RECT),
}

impl TryInto<GraphicsCaptureItemType> for Target {
    type Error = windows::core::Error;

    /// 在 WGC 初始化 WinRT 后创建对应类型的采集对象。
    fn try_into(self) -> Result<GraphicsCaptureItemType, Self::Error> {
        // 保留窗口与显示器各自的系统捕获语义。
        match self {
            Self::Window(window, _) => window.try_into(),
            Self::Display(monitor, _) => monitor.try_into(),
        }
    }
}

#[derive(Default)]
struct WindowsRecorder {
    targets: Mutex<HashMap<String, Target>>,
    notify: Arc<Mutex<Option<Notify>>>,
    active: Mutex<Option<Recording>>,
}

/// 为当前宿主建立唯一的窗口引用表和通知入口。
pub fn make_engine() -> Result<Arc<dyn Engine>, Error> {
    // COM 和媒体资源在真正用到它们的工作线程初始化。
    Ok(Arc::new(WindowsRecorder::default()))
}

/// 排除自身、已关闭、最小化或由其他进程重用的窗口。
fn available(target: Window, pid: u32) -> bool {
    // HWND 只借给系统查询，不拥有该窗口。
    target.is_valid()
        && pid != std::process::id()
        && target.process_id().ok() == Some(pid)
        && !unsafe { IsIconic(HWND(target.as_raw_hwnd())).as_bool() }
}

/// 读取显示器在虚拟桌面中的完整范围，用于核对选区与前台窗口的位置。
fn monitor_bounds(monitor: Monitor) -> Option<RECT> {
    // 副屏可以位于主屏左侧或上方，保留带符号的原点。
    let mut info = MONITORINFO {
        cbSize: std::mem::size_of::<MONITORINFO>() as u32,
        ..Default::default()
    };
    unsafe { GetMonitorInfoW(HMONITOR(monitor.as_raw_hmonitor()), &mut info).as_bool() }
        .then_some(info.rcMonitor)
}

impl Engine for WindowsRecorder {
    /// 以虚拟桌面的物理像素枚举显示器和可见窗口。
    fn sources(&self, _ctx: &Context) -> Result<Catalog, Error> {
        // 记录原始尺寸，启动后逐帧检查分辨率变化，避免裁剪到别处。
        let mut targets = HashMap::new();
        let mut displays = Vec::new();
        for monitor in Monitor::enumerate().map_err(Error::other)? {
            let Some(rect) = monitor_bounds(monitor) else { continue };
            let id = format!("{:?}", GUID::new().map_err(Error::other)?);
            targets.insert(id.clone(), Target::Display(monitor, rect));
            displays.push(Display {
                system_id: monitor.as_raw_hmonitor() as i64,
                source: Source {
                    id,
                    name: monitor.name().unwrap_or_else(|_| "显示器".into()),
                    x: rect.left.into(),
                    y: rect.top.into(),
                    width: (rect.right - rect.left).into(),
                    height: (rect.bottom - rect.top).into(),
                    scale: 1.0,
                },
            });
        }

        // 系统按前后顺序枚举，跳过期间消失、最小化或无权录制的窗口。
        let mut windows = Vec::new();
        for target in Window::enumerate().map_err(Error::other)? {
            let (Ok(pid), Ok(name), Ok(rect)) = (target.process_id(), target.title(), target.rect()) else {
                continue;
            };
            let (width, height) = (rect.right - rect.left, rect.bottom - rect.top);
            if !available(target, pid) || name.trim().is_empty() || width < 32 || height < 32 {
                continue;
            }
            let id = format!("{:?}", GUID::new().map_err(Error::other)?);
            targets.insert(id.clone(), Target::Window(target, pid));
            windows.push(Source {
                id,
                name,
                x: rect.left.into(),
                y: rect.top.into(),
                width: width.into(),
                height: height.into(),
                scale: 1.0,
            });
        }

        // 一次性切换引用表，旧选择在启动时会被拒绝。
        *self.targets.lock().unwrap() = targets;
        Ok(Catalog {
            granted: true,
            can_hide_cursor: GraphicsCaptureApi::is_cursor_settings_supported().unwrap_or(false),
            supports_audio: false,
            max_edge: media::MAX_EDGE,
            max_pixels: media::MAX_PIXELS,
            displays,
            windows,
        })
    }

    /// 桌面窗口捕获的可用性由创建 GraphicsCaptureItem 时的系统结果决定。
    fn request_access(&self) -> bool {
        // 此入口无需 macOS 的授权流程。
        true
    }

    /// Windows 的按键显示无需预先弹出授权窗口。
    fn prepare_access(&self, _ctx: &Context, _show_keys: bool, microphone: bool) -> Result<(), Error> {
        // 当前写入器只支持视频，避免在倒计时结束后才发现声音不可用。
        if microphone {
            return Err(Error::other("当前平台暂不支持麦克风录制"));
        }
        Ok(())
    }

    /// 保存宿主的通知回调，订阅关闭时解除引用。
    fn subscribe(&self, notify: Notify) -> Box<dyn Closer> {
        // 录制任务只克隆其启动时有效的回调。
        let slot = self.notify.clone();
        *slot.lock().unwrap() = Some(notify);
        closer(move || *slot.lock().unwrap() = None)
    }

    /// 核对来源类型、所有者和选区范围，只允许启动一条采集流。
    fn start(&self, _ctx: &Context, request: Request) -> Result<(), Error> {
        // 不以默认显示器替代已经失效的目标。
        let target = self.targets
            .lock()
            .unwrap()
            .get(&request.source_id)
            .copied()
            .ok_or_else(|| Error::other("请重新选择录制目标"))?;
        match (target, request.mode.as_str()) {
            (Target::Window(window, pid), "window") if available(window, pid) => {}
            (Target::Display(monitor, rect), "display" | "region") => {
                // 显示器位置变化也会让按键显示范围失效。
                if monitor_bounds(monitor) != Some(rect) {
                    return Err(Error::other("显示器已变更，请重新选择"));
                }
                let width = i64::from(rect.right - rect.left);
                let height = i64::from(rect.bottom - rect.top);
                let r = &request.region;
                if request.mode == "region" && (r.width < 32 || r.height < 32 || r.x < 0 || r.y < 0
                    || r.x > width - r.width || r.y > height - r.height)
                {
                    return Err(Error::other("选区无效，请重新框选"));
                }
            }
            _ => return Err(Error::other("录制目标不可用，请重新选择")),
        }
        let notify = self.notify.lock().unwrap().clone().ok_or(Error::Closed)?;

        // 媒体线程的生命周期由同一会话的停止命令管理。
        let mut active = self.active.lock().unwrap();
        if active.is_some() {
            return Err(Error::other("已有录制在进行"));
        }
        *active = Some(Recording::start(target, request, notify)?);
        Ok(())
    }

    /// 只向当前录制的编码线程发送暂停或继续命令。
    fn set_paused(&self, _ctx: &Context, session_id: String, paused: bool) -> Result<Stats, Error> {
        // 旧菜单的请求不能改变新会话的时间轴。
        let active = self.active.lock().unwrap();
        let recording = active.as_ref()
            .filter(|item| item.id == session_id)
            .ok_or_else(|| Error::other("录制会话已失效"))?;
        recording.set_paused(paused)
    }

    /// 停止本次捕获并等到编码线程完成封装。
    fn stop(&self, _ctx: &Context, session_id: String) -> Result<Stats, Error> {
        // 核对会话后移出资源，避免持锁等待编码器。
        let mut active = self.active.lock().unwrap();
        if active.as_ref().is_none_or(|item| item.id != session_id) {
            return Err(Error::other("录制会话已失效"));
        }
        let recording = active.take().ok_or(Error::Closed)?;
        drop(active);
        recording.finish()
    }

    /// 通过新的 Media Foundation 读取器核对媒体信息。
    fn inspect(&self, _ctx: &Context, path: String) -> Result<Media, Error> {
        // 原片与成品走相同的检查路径。
        media::inspect(&path).map_err(Error::other)
    }
}

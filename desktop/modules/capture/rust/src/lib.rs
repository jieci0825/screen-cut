//! Windows 指定窗口录制。系统句柄和像素数据只在原生模块内流转。
mod key_overlay;
mod media;
mod mygo;
mod recorder;

use mygo::{closer, Catalog, Closer, Context, Engine, Error, Media, Request, Stats, Update, Window};
use recorder::Recording;
use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use windows::core::GUID;
use windows::Win32::Foundation::HWND;
use windows::Win32::UI::WindowsAndMessaging::IsIconic;
use windows_capture::graphics_capture_api::GraphicsCaptureApi;
use windows_capture::window::Window as Target;

type Notify = Arc<dyn Fn(Update) + Send + Sync>;

#[derive(Default)]
struct WindowsRecorder {
    targets: Mutex<HashMap<String, (Target, u32)>>,
    notify: Arc<Mutex<Option<Notify>>>,
    active: Mutex<Option<Recording>>,
}

/// 为当前宿主建立唯一的窗口引用表和通知入口。
pub fn make_engine() -> Result<Arc<dyn Engine>, Error> {
    // COM 和媒体资源在真正用到它们的工作线程初始化。
    Ok(Arc::new(WindowsRecorder::default()))
}

/// 排除自身、已关闭、最小化或由其他进程重用的窗口。
fn available(target: Target, pid: u32) -> bool {
    // HWND 只借给系统查询，不拥有该窗口。
    target.is_valid()
        && pid != std::process::id()
        && target.process_id().ok() == Some(pid)
        && !unsafe { IsIconic(HWND(target.as_raw_hwnd())).as_bool() }
}

impl Engine for WindowsRecorder {
    /// 枚举可见的顶层窗口并分配本次列表专用的随机引用。
    fn sources(&self, _ctx: &Context) -> Result<Catalog, Error> {
        // 逐个跳过在枚举过程中消失或无法访问的窗口。
        let mut targets = HashMap::new();
        let mut windows = Vec::new();
        for target in Target::enumerate().map_err(Error::other)? {
            let (Ok(pid), Ok(name), Ok(width), Ok(height)) = (
                target.process_id(),
                target.title(),
                target.width(),
                target.height(),
            ) else {
                continue;
            };
            if !available(target, pid) || name.trim().is_empty() || width < 32 || height < 32 {
                continue;
            }
            let id = format!("{:?}", GUID::new().map_err(Error::other)?);
            targets.insert(id.clone(), (target, pid));
            windows.push(Window {
                id,
                name,
                width: width.into(),
                height: height.into(),
            });
        }

        // 一次性切换引用表，旧选择在启动时会被拒绝。
        *self.targets.lock().unwrap() = targets;
        Ok(Catalog {
            granted: true,
            can_hide_cursor: GraphicsCaptureApi::is_cursor_settings_supported().unwrap_or(false),
            supports_audio: false,
            windows,
        })
    }

    /// 桌面窗口捕获的可用性由创建 GraphicsCaptureItem 时的系统结果决定。
    fn request_access(&self) -> bool {
        // 此入口无需 macOS 的授权流程。
        true
    }

    /// 保存宿主的通知回调，订阅关闭时解除引用。
    fn subscribe(&self, notify: Notify) -> Box<dyn Closer> {
        // 录制任务只克隆其启动时有效的回调。
        let slot = self.notify.clone();
        *slot.lock().unwrap() = Some(notify);
        closer(move || *slot.lock().unwrap() = None)
    }

    /// 验证临时窗口引用，只允许启动一条采集流。
    fn start(&self, _ctx: &Context, request: Request) -> Result<(), Error> {
        // 再次检查所属进程，找不到来源时禁止回退到桌面。
        let (target, pid) = self.targets
            .lock()
            .unwrap()
            .get(&request.source_id)
            .copied()
            .ok_or_else(|| Error::other("请重新选择窗口"))?;
        if !available(target, pid) {
            return Err(Error::other("目标窗口已关闭或最小化"));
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

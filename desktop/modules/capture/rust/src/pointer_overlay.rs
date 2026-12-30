//! 在编码线程合成鼠标效果，桌面指针的大小和形状保持不变。
use crate::mygo::Request;
use crate::recorder::InputTarget;
use std::mem::size_of;
use std::time::Instant;
use windows::core::{Error, Owned, Result};
use windows::Win32::Foundation::{HWND, POINT, RECT};
use windows::Win32::Graphics::Dwm::{DwmGetWindowAttribute, DWMWA_EXTENDED_FRAME_BOUNDS};
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::UI::Input::KeyboardAndMouse::{GetAsyncKeyState, VK_LBUTTON, VK_MBUTTON, VK_RBUTTON};
use windows::Win32::UI::WindowsAndMessaging::{
    DrawIconEx, GetAncestor, GetCursorInfo, GetIconInfo, WindowFromPoint, CURSORINFO, CURSOR_SHOWING,
    DI_NORMAL, GA_ROOT, HCURSOR, ICONINFO,
};

pub struct PointerOverlay {
    zoom: f64,
    draws_clicks: bool,
    ripple: bool,
    buttons: Option<u8>,
    click: Option<(POINT, Instant)>,
    position: Option<POINT>,
    image: Option<CursorImage>,
    dirty: bool,
}

impl PointerOverlay {
    /// 隐藏指针时也关闭点击提示，默认大小且无提示时沿用系统原帧。
    pub fn new(request: &Request) -> Option<Self> {
        // 指针和键帽独立启用，鼠标效果不依赖键盘监控。
        let draws_clicks = request.effects.click_effect != "none";
        let zoom = request.effects.pointer_size as f64 / 100.0;
        if request.hide_cursor || (zoom <= 1.0 && !draws_clicks) {
            return None;
        }
        Some(Self {
            zoom,
            draws_clicks,
            ripple: request.effects.click_effect == "ripple",
            buttons: None,
            click: None,
            position: None,
            image: None,
            dirty: false,
        })
    }

    /// 只对鼠标键从松开到按下的变化触发一次动画，拖动期间不重复触发。
    fn clicked(&mut self) -> bool {
        // 第一次采样建立基准，避免将录制按钮或暂停时按住的键算作新点击。
        let mut down = 0u8;
        for (index, key) in [VK_LBUTTON, VK_RBUTTON, VK_MBUTTON].iter().enumerate() {
            if unsafe { GetAsyncKeyState(i32::from(key.0)) } < 0 {
                down |= 1 << index;
            }
        }
        self.buttons.replace(down).is_some_and(|previous| down & !previous != 0)
    }

    /// 把指针热点换算到实际视频画布，窗口被其他应用遮挡时忽略遮挡物上的操作。
    fn locate(target: InputTarget, width: u32, height: u32) -> Option<(POINT, f64, HCURSOR)> {
        // 借用系统指针句柄，窗口模式额外校验命中位置和原始进程。
        let mut cursor = CURSORINFO {
            cbSize: size_of::<CURSORINFO>() as u32,
            ..Default::default()
        };
        unsafe { GetCursorInfo(&mut cursor) }.ok()?;
        if cursor.flags != CURSOR_SHOWING || cursor.hCursor.is_invalid() {
            return None;
        }
        let point = cursor.ptScreenPos;
        let area = match target {
            InputTarget::Area(rect) => rect,
            InputTarget::Window(window, pid) => unsafe {
                let handle = HWND(window.as_raw_hwnd());
                if GetAncestor(WindowFromPoint(point), GA_ROOT) != handle || window.process_id().ok()? != pid {
                    return None;
                }
                let mut rect = RECT::default();
                DwmGetWindowAttribute(
                    handle,
                    DWMWA_EXTENDED_FRAME_BOUNDS,
                    std::ptr::addr_of_mut!(rect).cast(),
                    size_of::<RECT>() as u32,
                ).ok()?;
                rect
            },
        };
        if point.x < area.left || point.x >= area.right || point.y < area.top || point.y >= area.bottom {
            return None;
        }

        // 先减去选区在虚拟桌面的原点，再按编码器的等比缩放和居中留白定位。
        let w = f64::from(area.right - area.left);
        let h = f64::from(area.bottom - area.top);
        let scale = (f64::from(width) / w).min(f64::from(height) / h);
        let left = (width - (w * scale).round() as u32) / 2;
        let top = (height - (h * scale).round() as u32) / 2;
        let position = POINT {
            x: left as i32 + (f64::from(point.x - area.left) * scale).floor() as i32,
            y: top as i32 + (f64::from(point.y - area.top) * scale).floor() as i32,
        };
        Some((position, scale, cursor.hCursor))
    }

    /// 固定点击中心，只有放大的指针需要跟随鼠标后续移动。
    pub fn update(&mut self, target: InputTarget, width: u32, height: u32) {
        // 录制范围外的按下也更新按钮状态，拖入范围不会产生虚假点击。
        let clicked = self.draws_clicks && self.clicked();
        if !clicked && self.zoom <= 1.0 {
            return;
        }
        let Some((point, scale, handle)) = Self::locate(target, width, height) else {
            self.dirty |= self.position.take().is_some();
            return;
        };
        if clicked {
            self.click = Some((point, Instant::now()));
        }
        if self.zoom <= 1.0 {
            return;
        }

        // 形状或采集比例变更时才重建指针位图，移动时只更新坐标。
        let scale = scale * self.zoom;
        if self.image.as_ref().is_none_or(|image| image.handle != handle || image.scale != scale) {
            self.image = CursorImage::load(handle, scale).ok();
            self.dirty = true;
        }
        self.dirty |= self.position.replace(point) != Some(point);
    }

    /// 暂停时清空指针和点击，恢复后重新采样。
    pub fn clear(&mut self) {
        // 补一张干净画面，避免暂停前的提示跨越到下一个片段。
        self.buttons = None;
        self.position = None;
        self.click = None;
        self.dirty = true;
    }

    /// 静止画面只在指针变化和动画期间补帧。
    pub fn needs_frame(&self) -> bool {
        // 动画的最后一次刷新会清掉点击图层。
        self.dirty || self.click.is_some()
    }

    /// 先画波纹或高亮，再让放大指针覆盖点击中心。
    pub fn blend(&mut self, pixels: &mut [u8], width: u32, height: u32) {
        // 波纹扩散 560 毫秒，高亮停留 300 毫秒后在 200 毫秒内淡出。
        if let Some((point, since)) = self.click {
            let age = since.elapsed().as_secs_f32();
            let progress = if self.ripple { age / 0.56 } else { ((age - 0.3) / 0.2).max(0.0) };
            if progress >= 1.0 {
                self.click = None;
            } else {
                let alpha = 1.0 - progress;
                let zoom = if self.ripple { 1.5 - 1.2 * alpha.powi(3) } else { 1.0 };
                let radius = (height as f32 * 0.02).clamp(12.0, 48.0) * zoom;
                let edge = (radius + radius * 0.06 + 1.0).ceil() as i32;
                let color = if self.ripple { [255u8, 234, 200] } else { [112, 231, 255] };

                // 只遍历圆周附近的小矩形，边界平滑过渡并裁剪到视频范围。
                for y in (point.y - edge).max(0)..=(point.y + edge).min(height as i32 - 1) {
                    for x in (point.x - edge).max(0)..=(point.x + edge).min(width as i32 - 1) {
                        let distance = (((x - point.x).pow(2) + (y - point.y).pow(2)) as f32).sqrt();
                        let coverage = if self.ripple {
                            (0.5 + (radius * 0.052).max(0.8) - (distance - radius).abs()).clamp(0.0, 1.0)
                        } else {
                            (0.5 + radius - distance).clamp(0.0, 1.0) * 0.65
                        };
                        let dst = (y as usize * width as usize + x as usize) * 4;
                        for (channel, value) in pixels[dst..dst + 3].iter_mut().zip(color) {
                            let base = f32::from(*channel);
                            *channel = (base + (f32::from(value) - base) * coverage * alpha).round() as u8;
                        }
                    }
                }
            }
        }
        if let (Some(point), Some(image)) = (self.position, &self.image) {
            image.blend(pixels, width, height, point);
        }
        self.dirty = false;
    }
}

struct CursorImage {
    handle: HCURSOR,
    scale: f64,
    width: i32,
    height: i32,
    hot_x: i32,
    hot_y: i32,
    samples: Vec<u8>,
}

impl CursorImage {
    /// 让系统分别在黑底和白底上绘制指针，兼容带透明度的彩色指针和反色文本光标。
    fn load(handle: HCURSOR, scale: f64) -> Result<Self> {
        // GetIconInfo 返回的两张位图由调用者释放，单色指针的蒙版包含两倍高度。
        unsafe {
            let mut icon = ICONINFO::default();
            GetIconInfo(handle.into(), &mut icon)?;
            let _mask = Owned::new(icon.hbmMask);
            let _color = Owned::new(icon.hbmColor);
            let mut size = BITMAP::default();
            if GetObjectW(
                icon.hbmMask.into(),
                size_of::<BITMAP>() as i32,
                Some(std::ptr::addr_of_mut!(size).cast()),
            ) == 0 {
                return Err(Error::from_thread());
            }
            let rows = if icon.hbmColor.is_invalid() { size.bmHeight / 2 } else { size.bmHeight };
            let width = (f64::from(size.bmWidth) * scale).round().clamp(1.0, 512.0) as i32;
            let height = (f64::from(rows) * scale).round().clamp(1.0, 512.0) as i32;
            let info = BITMAPINFO {
                bmiHeader: BITMAPINFOHEADER {
                    biSize: size_of::<BITMAPINFOHEADER>() as u32,
                    biWidth: width,
                    biHeight: -2 * height,
                    biPlanes: 1,
                    biBitCount: 32,
                    biCompression: BI_RGB.0,
                    ..Default::default()
                },
                ..Default::default()
            };

            // 两种底色共用一张自顶向下的位图，只缓存指针像素，不复制录屏内容。
            let mut bits = std::ptr::null_mut();
            let bitmap = Owned::new(CreateDIBSection(None, &info, DIB_RGB_COLORS, &mut bits, None, 0)?);
            if bits.is_null() {
                return Err(Error::from_thread());
            }
            let dc = CreateCompatibleDC(None);
            if dc.is_invalid() {
                return Err(Error::from_thread());
            }
            let bytes = (width * height * 4) as usize;
            std::ptr::write_bytes(bits.cast::<u8>(), 0, bytes);
            std::ptr::write_bytes(bits.cast::<u8>().add(bytes), 255, bytes);
            SelectObject(dc, (*bitmap).into());
            let draw = DrawIconEx(dc, 0, 0, handle.into(), width, height, 0, None, DI_NORMAL)
                .and_then(|_| DrawIconEx(dc, 0, height, handle.into(), width, height, 0, None, DI_NORMAL))
                .and_then(|_| GdiFlush().ok());
            let _ = DeleteDC(dc);
            draw?;
            Ok(Self {
                handle,
                scale,
                width,
                height,
                hot_x: (f64::from(icon.xHotspot) * scale).round() as i32,
                hot_y: (f64::from(icon.yHotspot) * scale).round() as i32,
                samples: std::slice::from_raw_parts(bits.cast::<u8>(), 2 * bytes).to_vec(),
            })
        }
    }

    /// 按热点对齐指针，使用原画面的各通道数值在两份采样间插值。
    fn blend(&self, pixels: &mut [u8], width: u32, height: u32, point: POINT) {
        // 热点靠近边缘时裁掉画面外的部分，不能把相邻行当作延伸画布。
        let left = point.x - self.hot_x;
        let top = point.y - self.hot_y;
        let (black, white) = self.samples.split_at(self.samples.len() / 2);
        for y in top.max(0)..(top + self.height).min(height as i32) {
            for x in left.max(0)..(left + self.width).min(width as i32) {
                let src = ((y - top) * self.width + x - left) as usize * 4;
                let dst = (y as usize * width as usize + x as usize) * 4;
                for c in 0..3 {
                    let value = u32::from(pixels[dst + c]);
                    let sample = u32::from(black[src + c]) * (255 - value) + u32::from(white[src + c]) * value;
                    pixels[dst + c] = ((sample + 127) / 255) as u8;
                }
            }
        }
    }
}

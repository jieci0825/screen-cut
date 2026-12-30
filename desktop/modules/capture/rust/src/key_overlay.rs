//! 在编码线程为录制范围内的前台窗口绘制按键，不安装系统钩子。
use crate::mygo::InputEffects;
use crate::recorder::InputTarget;
use std::mem::size_of;
use std::time::{Duration, Instant};
use windows::core::{w, Error, Owned, Result};
use windows::Win32::Foundation::{COLORREF, HWND, RECT, SIZE};
use windows::Win32::Graphics::Dwm::{DwmGetWindowAttribute, DWMWA_EXTENDED_FRAME_BOUNDS};
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::UI::Input::KeyboardAndMouse::*;
use windows::Win32::UI::WindowsAndMessaging::{
    GetClassNameW, GetGUIThreadInfo, GetWindowLongW, GetWindowThreadProcessId, ES_PASSWORD,
    GUITHREADINFO, GWL_STYLE,
};
use windows_capture::window::Window;

#[derive(Default)]
pub struct KeyOverlay {
    window: Option<Window>,
    pressed: Vec<VIRTUAL_KEY>,
    displayed: Vec<VIRTUAL_KEY>,
    repeats: u32,
    released: Option<Instant>,
    mask: Vec<u8>,
    offset: usize,
    opacity: u32,
    pub dirty: bool,
}

impl KeyOverlay {
    /// 只在用户开启按键显示、首帧已到达且目标位于前台时读取当前键位。
    pub fn update(&mut self, target: InputTarget, width: u32, height: u32, effects: &InputEffects) -> Result<()> {
        // 即使两个窗口都在录制范围内，组合键和连按次数也不能跨窗口累计。
        let Some(window) = active_window(target) else {
            self.clear();
            return Ok(());
        };
        if self.window != Some(window) {
            self.clear();
            self.window = Some(window);
        }
        let now = Instant::now();
        let mut down = Vec::new();
        // 只取当前按下状态。左右修饰键合并，排除鼠标和游戏手柄。
        for key in [VK_CONTROL, VK_MENU, VK_SHIFT, VK_LWIN, VK_RWIN] {
            if unsafe { GetAsyncKeyState(i32::from(key.0)) } < 0 {
                down.push(key);
            }
        }
        // 仅组合键模式下，必须同时有修饰键（含 Shift）和普通键才显示。
        let modifiers = down.len();
        let combinations_only = effects.key_content == "combinations";
        if !combinations_only || modifiers > 0 {
            for code in VK_BACK.0..=VK_OEM_CLEAR.0 {
                if matches!(code, 16..=18 | 91..=92 | 160..=165 | 195..=218) {
                    continue;
                }
                if unsafe { GetAsyncKeyState(i32::from(code)) } < 0 {
                    down.push(VIRTUAL_KEY(code));
                }
            }
        }
        if combinations_only && down.len() == modifiers {
            down.clear();
        }

        // 相同组合连续敲击时合并计数，按住不重复绘制文字。
        if down != self.pressed {
            if down.is_empty() {
                self.released = Some(now);
            } else if down.iter().any(|key| !self.pressed.contains(key)) {
                // 松开部分按键不覆盖刚才的完整组合，直到下一次按下。
                if Window::foreground().ok() != Some(window) {
                    self.clear();
                    return Ok(());
                }
                self.repeats = if down == self.displayed { self.repeats + 1 } else { 1 };
                self.displayed.clone_from(&down);
                self.released = None;
                let thread = unsafe { GetWindowThreadProcessId(HWND(window.as_raw_hwnd()), None) };
                let layout = unsafe { GetKeyboardLayout(thread) };
                let mut labels: Vec<String> = down.iter().map(|key| label(*key, layout)).collect();
                if self.repeats > 1 {
                    labels.push(format!("×{}", self.repeats));
                }
                self.draw(labels, width, height, effects)?;
                self.opacity = 255;
                self.dirty = true;
            }
            self.pressed = down;
        }

        // 松开后按偏好停留，再用 200 毫秒淡出。
        if let Some(released) = self.released {
            let hold = Duration::from_millis(effects.key_duration_ms as u64);
            let fade = now.duration_since(released).saturating_sub(hold);
            if fade >= Duration::from_millis(200) {
                self.clear();
            } else {
                let opacity = 255 - fade.as_millis() as u32 * 255 / 200;
                self.dirty |= self.opacity != opacity;
                self.opacity = opacity;
            }
        }
        Ok(())
    }

    /// 键帽消失时需要再写一帧，避免在静止画面中残留。
    pub(super) fn clear(&mut self) {
        // 上一组按键不跨越失焦、暂停或淡出边界。
        if !self.mask.is_empty() {
            *self = Self {
                dirty: true,
                ..Self::default()
            };
        }
    }

    /// 将按键绘制成一条灰度蒙版，复用到下一次组合改变。
    fn draw(&mut self, keys: Vec<String>, width: u32, height: u32, effects: &InputEffects) -> Result<()> {
        // 按左右留白后的可用宽度缩放较长的组合键。
        let inset = width * 4 / 100;
        let available = width - 2 * inset;
        let mut words: Vec<Vec<u16>> = keys.iter().map(|key| key.encode_utf16().collect()).collect();
        let units: u32 = words.iter().map(|word| word.len() as u32 + 2).sum();
        let preferred = (height * 3 / 100).clamp(14, 64) * effects.key_size as u32 / 100;
        let size = preferred.min(available / units).min(height / 8).max(1) as i32;
        let gap = (size / 4).max(1);
        let cap = (size * 7 + 3) / 4;
        let info = BITMAPINFO {
            bmiHeader: BITMAPINFOHEADER {
                biSize: size_of::<BITMAPINFOHEADER>() as u32,
                biWidth: width as i32,
                biHeight: -cap,
                biPlanes: 1,
                biBitCount: 32,
                biCompression: BI_RGB.0,
                ..Default::default()
            },
            ..Default::default()
        };

        // 仅在内存中使用系统字体，先释放绘图上下文，再释放位图和字体。
        unsafe {
            let mut bits = std::ptr::null_mut();
            let bitmap = Owned::new(CreateDIBSection(None, &info, DIB_RGB_COLORS, &mut bits, None, 0)?);
            let font = Owned::new(CreateFontW(
                -size, 0, 0, 0, FW_SEMIBOLD.0 as i32, 0, 0, 0, DEFAULT_CHARSET, OUT_DEFAULT_PRECIS,
                CLIP_DEFAULT_PRECIS, ANTIALIASED_QUALITY, 0, w!("Segoe UI"),
            ));
            if font.is_invalid() || bits.is_null() {
                return Err(Error::from_thread());
            }
            let dc = CreateCompatibleDC(None);
            if dc.is_invalid() {
                return Err(Error::from_thread());
            }
            let len = width as usize * cap as usize;
            std::ptr::write_bytes(bits.cast::<u8>(), 0, len * 4);
            SelectObject(dc, (*bitmap).into());
            SelectObject(dc, (*font).into());
            SelectObject(dc, GetStockObject(DC_BRUSH));
            SelectObject(dc, GetStockObject(NULL_PEN));
            SetDCBrushColor(dc, COLORREF(0x181818));
            SetTextColor(dc, COLORREF(0xffffff));
            SetBkMode(dc, TRANSPARENT);

            // 先量取每个键帽的实际宽度，再以整组键帽（含连按次数）对齐。
            let spans: Vec<_> = words.iter().map(|word| {
                let mut text = SIZE::default();
                let _ = GetTextExtentPoint32W(dc, word, &mut text);
                cap.max(text.cx + size)
            }).collect();
            let total = spans.iter().sum::<i32>() + (spans.len() as i32 - 1) * gap;
            let free = (width as i32 - total).max(0);
            let mut x = match effects.key_position.as_str() {
                "center" => free / 2,
                "right" => (free - inset as i32).max(0),
                _ => inset as i32,
            };
            for (word, span) in words.iter_mut().zip(spans) {
                let mut bounds = RECT {
                    left: x,
                    top: 0,
                    right: x + span,
                    bottom: cap,
                };
                let _ = RoundRect(dc, x, 0, x + span, cap, size / 2, size / 2);
                DrawTextW(dc, word, &mut bounds, DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX);
                x += span + gap;
            }

            // 完成 GDI 绘制后才能读取像素，零值区域保持原视频内容。
            let flushed = GdiFlush();
            let _ = DeleteDC(dc);
            flushed.ok()?;
            let pixels = std::slice::from_raw_parts(bits.cast::<u8>(), len * 4);
            self.mask = pixels.chunks_exact(4).map(|pixel| pixel[0]).collect();
            self.offset = (height as usize - cap as usize - (height * 65 / 1000) as usize) * width as usize;
        }
        Ok(())
    }

    /// 只修改交给编码器的副本，深色底板半透明，白色文字保持清晰。
    pub fn blend(&self, pixels: &mut [u8]) {
        // 未显示键帽时无需触碰任何像素。
        for (pixel, &shade) in pixels[self.offset * 4..].chunks_exact_mut(4).zip(&self.mask) {
            if shade == 0 {
                continue;
            }
            let value = u32::from(shade);
            let alpha = self.opacity * (204 + value / 5) / 255;
            for channel in &mut pixel[..3] {
                *channel = ((u32::from(*channel) * (255 - alpha) + value * alpha) / 255) as u8;
            }
        }
    }
}

/// 返回本次录制允许显示按键的前台窗口，跳过系统密码编辑控件。
fn active_window(target: InputTarget) -> Option<Window> {
    // 检查焦点和控件样式，不读取控件中的文本。
    let mut info = GUITHREADINFO {
        cbSize: size_of::<GUITHREADINFO>() as u32,
        ..Default::default()
    };
    unsafe {
        GetGUIThreadInfo(0, &mut info).ok()?;
        if info.hwndActive.is_invalid() || info.hwndFocus.is_invalid() {
            return None;
        }
        if GetWindowLongW(info.hwndFocus, GWL_STYLE) & ES_PASSWORD != 0 {
            let mut name = [0; 64];
            let n = GetClassNameW(info.hwndFocus, &mut name);
            let class = String::from_utf16_lossy(&name[..n as usize]).to_ascii_lowercase();
            if class == "edit" || class.starts_with("richedit") {
                return None;
            }
        }

        // 独立窗口要匹配原进程。全屏和选区按可见边界判断，排除延伸到邻屏的隐形边框。
        let window = Window::from_raw_hwnd(info.hwndActive.0);
        let pid = window.process_id().ok()?;
        match target {
            InputTarget::Window(selected, owner) => {
                if window != selected || pid != owner {
                    return None;
                }
            }
            InputTarget::Area(area) => {
                if pid == std::process::id() || !window.is_valid() {
                    return None;
                }
                let mut frame = RECT::default();
                DwmGetWindowAttribute(
                    info.hwndActive,
                    DWMWA_EXTENDED_FRAME_BOUNDS,
                    std::ptr::addr_of_mut!(frame).cast(),
                    size_of::<RECT>() as u32,
                ).ok()?;
                if !IntersectRect(&mut RECT::default(), &area, &frame).as_bool() {
                    return None;
                }
            }
        }
        Some(window)
    }
}

/// 按当前窗口的键盘布局显示按键名称，不解析输入法或粘贴的文本。
fn label(key: VIRTUAL_KEY, layout: HKL) -> String {
    // 统一修饰键和导航键，其他键使用系统提供的字符或键名。
    match key {
        VK_CONTROL => "Ctrl".into(),
        VK_MENU => "Alt".into(),
        VK_SHIFT => "Shift".into(),
        VK_LWIN | VK_RWIN => "Win".into(),
        VK_RETURN => "Enter".into(),
        VK_ESCAPE => "Esc".into(),
        VK_SPACE => "Space".into(),
        VK_LEFT => "←".into(),
        VK_UP => "↑".into(),
        VK_RIGHT => "→".into(),
        VK_DOWN => "↓".into(),
        _ => unsafe {
            let code = u32::from(key.0);
            let character = MapVirtualKeyExW(code, MAPVK_VK_TO_CHAR, Some(layout));
            if let Some(ch) = char::from_u32(character & 0xffff).filter(|ch| !ch.is_control()) {
                return ch.to_string();
            }
            let scan = MapVirtualKeyExW(code, MAPVK_VK_TO_VSC_EX, Some(layout));
            let extended = if scan > 255 { 1 << 24 } else { 0 };
            let mut name = [0; 48];
            let n = GetKeyNameTextW(((scan as i32 & 255) << 16) | extended, &mut name);
            if n > 0 {
                String::from_utf16_lossy(&name[..n as usize])
            } else {
                format!("Key {code}")
            }
        },
    }
}

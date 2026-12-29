import AppKit
import Carbon.HIToolbox

/// 只观察目标进程收到的按键，键帽留在本次录制内，不发送到宿主。
@MainActor final class KeyDisplay {
    private let pid: pid_t
    private let windowID: CGWindowID
    private let writer: VideoWriter
    private var tap: CFMachPort?
    private var focusTimer: DispatchSourceTimer?
    private var pressed: [(code: UInt16, label: String)] = []
    private var modifiers: [String] = []
    private var fnHeld = false

    /// 使用开始录制时重新核对过的窗口和进程。
    init(pid: pid_t, windowID: CGWindowID, writer: VideoWriter) {
        // 不跨会话复用按键状态。
        self.pid = pid
        self.windowID = windowID
        self.writer = writer
    }

    /// 在主线程被动接收目标进程的事件，不能修改或拦截正常输入。
    func start() throws {
        // 仅启用键盘事件，监听器与本次录制一起从主线程移除。
        let mask = [CGEventType.keyDown, .keyUp, .flagsChanged].reduce(CGEventMask(0)) {
            $0 | (1 << $1.rawValue)
        }
        guard let tap = CGEvent.tapCreateForPid(
            pid: pid,
            place: .tailAppendEventTap,
            options: .listenOnly,
            eventsOfInterest: mask,
            callback: { _, type, event, info in
                if let info {
                    MainActor.assumeIsolated {
                        let display = Unmanaged<KeyDisplay>.fromOpaque(info).takeUnretainedValue()
                        display.receive(type, event)
                    }
                }
                return Unmanaged.passUnretained(event)
            },
            userInfo: Unmanaged.passUnretained(self).toOpaque()
        ), let source = CFMachPortCreateRunLoopSource(nil, tap, 0) else {
            throw recordingError("无法显示目标窗口的按键，请检查输入监控权限，或关闭显示按键后重试。")
        }
        self.tap = tap
        CFRunLoopAddSource(CFRunLoopGetMain(), source, .commonModes)

        // 按住按键后切换窗口可能收不到松开事件，及时移除仍在显示的组合。
        let timer = DispatchSource.makeTimerSource(queue: .main)
        timer.schedule(deadline: .now() + .milliseconds(150), repeating: .milliseconds(150))
        timer.setEventHandler { [weak self] in
            guard let self, !self.pressed.isEmpty || !self.modifiers.isEmpty else { return }
            if !self.isTargetActive() { self.clear() }
        }
        timer.resume()
        focusTimer = timer
    }

    /// 正常停止和启动失败都要先撤销系统回调。
    func stop() {
        // 主线程串行移除事件源，避免回调访问已释放的会话。
        if let tap { CFMachPortInvalidate(tap) }
        tap = nil
        focusTimer?.cancel()
        focusTimer = nil
        pressed.removeAll()
        modifiers.removeAll()
        fnHeld = false
    }

    /// 安全输入、应用失焦或同一应用切到另一个窗口时都不生成键帽。
    private func isTargetActive() -> Bool {
        // 系统安全输入期间和应用退到后台时都不展示按键。
        guard !IsSecureEventInputEnabled(), NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
              let windows = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID)
                  as? [[String: Any]] else { return false }

        // 按前后顺序跳过共享提示等小浮层，遇到同一应用的第一个可录窗口就停止。
        for window in windows {
            guard window[kCGWindowOwnerPID as String] as? pid_t == pid else { continue }
            guard let layer = window[kCGWindowLayer as String] as? Int,
                  let bounds = window[kCGWindowBounds as String] as? [String: Any],
                  let frame = CGRect(dictionaryRepresentation: bounds as CFDictionary) else { return false }
            guard isRecordableWindow(layer: layer, frame: frame) else { continue }
            return window[kCGWindowNumber as String] as? CGWindowID == windowID
        }
        return false
    }

    /// 焦点丢失后不保留上一窗口的修饰键。
    private func clear() {
        // 重新激活时必须从下一次按下开始显示。
        pressed.removeAll()
        modifiers.removeAll()
        fnHeld = false
        writer.showKeys([])
    }

    /// 组合键同时显示，按住产生的自动重复不累计为多次点击。
    private func receive(_ type: CGEventType, _ event: CGEvent) {
        // 系统中断监听时保留已经录制的画面，明确通知用户。
        if type == .tapDisabledByUserInput || type == .tapDisabledByTimeout {
            clear()
            stop()
            writer.queue.async { [writer] in writer.warn("按键显示已中断，画面继续录制。") }
            return
        }
        guard isTargetActive(), let key = NSEvent(cgEvent: event) else {
            clear()
            return
        }
        if type == .keyDown && key.isARepeat { return }

        // 功能键与方向键也可能携带 function 标记，只有物理 Fn 才单独显示。
        let flags = key.modifierFlags
        if key.keyCode == 63 { fnHeld = flags.contains(.function) }
        let previousCount = modifiers.count
        modifiers = []
        if fnHeld { modifiers.append("fn") }
        if flags.contains(.control) { modifiers.append("⌃") }
        if flags.contains(.option) { modifiers.append("⌥") }
        if flags.contains(.shift) { modifiers.append("⇧") }
        if flags.contains(.command) { modifiers.append("⌘") }

        // 保留同时按住的键；松开时让最后一个完整组合停留片刻。
        pressed.removeAll { $0.code == key.keyCode }
        if type == .keyDown {
            pressed.append((key.keyCode, Self.label(key)))
        } else if type == .flagsChanged && key.keyCode == 57 {
            writer.showKeys(modifiers + ["Caps Lock"])
            writer.showKeys(nil)
            return
        }
        if pressed.isEmpty && modifiers.isEmpty {
            writer.showKeys(nil)
        } else if type == .keyDown || modifiers.count > previousCount {
            writer.showKeys(modifiers + pressed.map(\.label))
        }
    }

    /// 使用当前键盘布局的键名，不读取输入框或输入法的最终文本。
    private static func label(_ key: NSEvent) -> String {
        // 空白、导航、编辑和功能键需要显式的可读标签。
        if let name = names[key.keyCode] { return name }
        if let value = key.characters(byApplyingModifiers: [])?.first, !value.isWhitespace,
           value.unicodeScalars.allSatisfy({ !$0.properties.isDefaultIgnorableCodePoint && $0.value >= 32 }) {
            return String(value).uppercased()
        }
        return "Key \(key.keyCode)"
    }

    private static let names: [UInt16: String] = [
        36: "↵",
        48: "Tab",
        49: "Space",
        51: "⌫",
        53: "Esc",
        64: "F17",
        71: "Clear",
        72: "Vol +",
        73: "Vol −",
        74: "Mute",
        76: "Enter",
        79: "F18",
        80: "F19",
        90: "F20",
        93: "¥",
        94: "_",
        95: ",",
        96: "F5",
        97: "F6",
        98: "F7",
        99: "F3",
        100: "F8",
        101: "F9",
        102: "英数",
        103: "F11",
        104: "かな",
        105: "F13",
        106: "F16",
        107: "F14",
        109: "F10",
        111: "F12",
        113: "F15",
        114: "Help",
        115: "Home",
        116: "PgUp",
        117: "Del",
        118: "F4",
        119: "End",
        120: "F2",
        121: "PgDn",
        122: "F1",
        123: "←",
        124: "→",
        125: "↓",
        126: "↑"
    ]
}

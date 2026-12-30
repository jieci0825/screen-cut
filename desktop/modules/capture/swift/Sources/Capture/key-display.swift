import AppKit
import Carbon.HIToolbox
import os

/// 鼠标和按键共用开录时确认的窗口身份或桌面范围。
enum InputTarget {
    case window(pid: pid_t, id: CGWindowID)
    case area(CGRect)
}

/// 只为录制范围内的前台窗口生成键帽，按键内容不发送到宿主。
@MainActor final class KeyDisplay {
    private static let logger = Logger(subsystem: "app.screencut.desktop", category: "KeyDisplay")
    private let target: InputTarget
    private let writer: VideoWriter
    private let combinationsOnly: Bool
    private var tap: CFMachPort?
    private var isPaused = false
    private var focusTimer: DispatchSourceTimer?
    private var lastWindowID: CGWindowID?
    private var pressed: [(code: UInt16, label: String)] = []
    private var modifiers: [String] = []
    private var fnHeld = false

    /// 使用开始录制时重新核对过的窗口或屏幕范围。
    init(target: InputTarget, writer: VideoWriter, effects: InputEffects) {
        // 不跨会话复用按键状态。
        self.target = target
        self.writer = writer
        combinationsOnly = effects.keyContent == "combinations"
    }

    /// 在主线程被动接收按键事件，不修改或拦截正常输入。
    func start() throws {
        // 仅启用键盘事件，监听器与本次录制一起从主线程移除。
        let mask = [CGEventType.keyDown, .keyUp, .flagsChanged].reduce(CGEventMask(0)) {
            $0 | (1 << $1.rawValue)
        }
        let callback: CGEventTapCallBack = { _, type, event, info in
            if let info {
                MainActor.assumeIsolated {
                    let display = Unmanaged<KeyDisplay>.fromOpaque(info).takeUnretainedValue()
                    display.receive(type, event)
                }
            }
            return Unmanaged.passUnretained(event)
        }

        // 独立窗口仍限定进程。全屏和选区跟随应用切换，在解析键名前核对目标窗口。
        let info = Unmanaged.passUnretained(self).toOpaque()
        let port: CFMachPort?
        switch target {
        case .window(let pid, _):
            port = CGEvent.tapCreateForPid(
                pid: pid,
                place: .tailAppendEventTap,
                options: .listenOnly,
                eventsOfInterest: mask,
                callback: callback,
                userInfo: info
            )
        case .area:
            port = CGEvent.tapCreate(
                tap: .cgAnnotatedSessionEventTap,
                place: .tailAppendEventTap,
                options: .listenOnly,
                eventsOfInterest: mask,
                callback: callback,
                userInfo: info
            )
        }
        guard let tap = port, let source = CFMachPortCreateRunLoopSource(nil, tap, 0) else {
            throw recordingError("无法显示按键，请检查输入监控权限，或关闭「显示按键」后重试。")
        }
        self.tap = tap
        CFRunLoopAddSource(CFRunLoopGetMain(), source, .commonModes)

        // 按住按键后切换窗口可能收不到松开事件，及时移除仍在显示的组合。
        let timer = DispatchSource.makeTimerSource(queue: .main)
        timer.schedule(deadline: .now() + .milliseconds(150), repeating: .milliseconds(150))
        timer.setEventHandler { [weak self] in
            guard let self, !self.pressed.isEmpty || !self.modifiers.isEmpty else { return }
            let window = self.activeProcess().flatMap { self.activeWindow(for: $0) }
            if window != self.lastWindowID { self.clear() }
        }
        timer.resume()
        focusTimer = timer
    }

    /// 暂停时关闭按键监听，继续录制后从新的组合开始。
    func setPaused(_ paused: Bool) {
        // 先更新暂停状态，避免迟到的超时通知重新启用监听。
        guard let tap else { return }
        isPaused = paused
        CGEvent.tapEnable(tap: tap, enable: !paused)
        if paused { clear() }
    }

    /// 正常停止和启动失败都要先撤销系统回调。
    func stop() {
        // 主线程串行移除事件源，避免回调访问已释放的会话。
        if let tap { CFMachPortInvalidate(tap) }
        tap = nil
        focusTimer?.cancel()
        focusTimer = nil
        lastWindowID = nil
        pressed.removeAll()
        modifiers.removeAll()
        fnHeld = false
    }

    /// 在筛选按键和查询窗口前，先确认允许接收输入的前台进程。
    private func activeProcess(for event: CGEvent? = nil) -> pid_t? {
        // 排除安全输入和采集流中已排除的本应用，切换应用时跳过发往旧进程的事件。
        guard !IsSecureEventInputEnabled(), let pid = NSWorkspace.shared.frontmostApplication?.processIdentifier,
              pid != getpid() else { return nil }
        if case .window(let owner, _) = target, owner != pid { return nil }
        if let event, case .area = target {
            let recipient = event.getIntegerValueField(.eventTargetUnixProcessID)
            if recipient > 0 && recipient != Int64(pid) { return nil }
        }
        return pid
    }

    /// 核对前台窗口是否属于录制范围，无法确认焦点时不显示。
    private func activeWindow(for pid: pid_t) -> CGWindowID? {
        // 按前后顺序跳过共享提示等小浮层，遇到同一应用的第一个可录窗口就停止。
        guard let windows = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID)
                  as? [[String: Any]] else { return nil }
        for window in windows {
            guard window[kCGWindowOwnerPID as String] as? pid_t == pid else { continue }
            guard let layer = window[kCGWindowLayer as String] as? Int,
                  let bounds = window[kCGWindowBounds as String] as? [String: Any],
                  let frame = CGRect(dictionaryRepresentation: bounds as CFDictionary),
                  let id = window[kCGWindowNumber as String] as? CGWindowID else { return nil }
            guard isRecordableWindow(layer: layer, frame: frame) else { continue }
            switch target {
            case .window(_, let selected):
                return id == selected ? id : nil
            case .area(let area):
                return area.intersection(frame).isEmpty ? nil : id
            }
        }
        return nil
    }

    /// 焦点丢失后不保留上一窗口的修饰键。
    private func clear() {
        // 重新激活时必须从下一次按下开始显示。
        guard lastWindowID != nil else { return }
        lastWindowID = nil
        pressed.removeAll()
        modifiers.removeAll()
        fnHeld = false
        writer.showKeys([])
    }

    /// 超时后尝试恢复本次监听，诊断日志只记录中断原因和恢复结果。
    private func handleInterruption(_ type: CGEventType, tap: CFMachPort) {
        // 中断期间可能漏掉松开事件，恢复后从新的组合开始。
        clear()

        // 只恢复超时的监听，尊重用户的停用操作，录制期间不重新申请权限。
        if type == .tapDisabledByUserInput {
            Self.logger.notice("系统因用户输入停用了按键监听。")
        } else if !CFMachPortIsValid(tap) {
            Self.logger.error("按键监听超时，原监听已失效。")
        } else if !CGPreflightListenEventAccess() {
            Self.logger.error("按键监听超时，输入监控权限不可用。")
        } else {
            // 系统启用接口没有返回值，回读监听状态确认恢复结果。
            CGEvent.tapEnable(tap: tap, enable: true)
            if CGEvent.tapIsEnabled(tap: tap) {
                Self.logger.notice("按键监听超时，已自动恢复。")
                return
            }
            Self.logger.error("按键监听超时，自动恢复失败。")
        }

        // 只在按键显示无法继续时警告，画面和声音仍正常录制。
        stop()
        writer.queue.async { [writer] in writer.warn("按键显示已中断，画面继续录制。") }
    }

    /// 组合键同时显示，按住产生的自动重复不累计为多次点击。
    private func receive(_ type: CGEventType, _ event: CGEvent) {
        // 暂停或停止后忽略已排队的回调，中断通知不作为键盘事件解析。
        guard let tap, !isPaused else { return }
        if type == .tapDisabledByUserInput || type == .tapDisabledByTimeout {
            handleInterruption(type, tap: tap)
            return
        }

        // 即使接下来会忽略该事件，进入安全输入或离开目标进程时也要清除旧键帽。
        guard let pid = activeProcess(for: event) else {
            clear()
            return
        }

        // 长按重复不改变键帽，按住期间的窗口切换由焦点计时器检查。
        if type == .keyDown && event.getIntegerValueField(.keyboardEventAutorepeat) != 0 { return }

        // 仅在没有待释放的按键时跳过孤立的松开事件和仅组合键模式下的普通输入。
        if pressed.isEmpty && modifiers.isEmpty {
            if type == .keyUp { return }
            if combinationsOnly, type == .keyDown,
               event.flags.isDisjoint(with: [.maskControl, .maskAlternate, .maskShift, .maskCommand, .maskSecondaryFn]) {
                return
            }
        }

        // 同一选区内也可能切换窗口，组合键和连按次数不能跨窗口累计。
        guard let id = activeWindow(for: pid), let key = NSEvent(cgEvent: event) else {
            clear()
            return
        }
        if lastWindowID != id { clear() }
        lastWindowID = id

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

        // 仅组合键模式下，独立输入不解析键名。松开最后一个修饰键也结束当前组合。
        if combinationsOnly && modifiers.isEmpty {
            pressed.removeAll()
            writer.showKeys(nil)
            return
        }

        // 保留同时按住的键；松开时让最后一个完整组合停留片刻。
        pressed.removeAll { $0.code == key.keyCode }
        if type == .keyDown {
            pressed.append((key.keyCode, Self.label(key)))
        } else if !combinationsOnly && type == .flagsChanged && key.keyCode == 57 {
            writer.showKeys(modifiers + ["Caps Lock"])
            writer.showKeys(nil)
            return
        }
        if pressed.isEmpty && (combinationsOnly || modifiers.isEmpty) {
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

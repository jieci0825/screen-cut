package host

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/egoist/mygo"

	"screen-cut/internal/recording"
)

// ShortcutAction 标识通用设置中可以绑定全局快捷键的操作。
type ShortcutAction string

const (
	showRecorder  ShortcutAction = "showRecorder"
	togglePause   ShortcutAction = "togglePause"
	stopRecording ShortcutAction = "stopRecording"
)

var shortcutActions = [...]ShortcutAction{showRecorder, togglePause, stopRecording}
var functionKey = regexp.MustCompile(`^F([1-9]|1[0-2])$`)

// Shortcuts 按操作存放 MyGo 快捷键，空字符串表示未绑定。
type Shortcuts struct {
	ShowRecorder  string `json:"showRecorder"`
	TogglePause   string `json:"togglePause"`
	StopRecording string `json:"stopRecording"`
}

// field 只允许修改设置窗口提供的三项操作。
func (s *Shortcuts) field(action ShortcutAction) *string {
	// 偏好和注册错误按同一组操作索引。
	switch action {
	case showRecorder:
		return &s.ShowRecorder
	case togglePause:
		return &s.TogglePause
	case stopRecording:
		return &s.StopRecording
	default:
		return nil
	}
}

// installShortcuts 独立恢复每个快捷键，被占用的组合保留在设置中供用户修改。
func (d *Desktop) installShortcuts() {
	// 只在应用真正退出时释放，取消退出后仍可继续控制录制。
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { mygo.GlobalShortcut.UnregisterAll() })
	for _, action := range shortcutActions {
		if err := d.registerShortcut(action, *d.prefs.Shortcuts.field(action)); err != nil {
			*d.shortcutIssues.field(action) = err.Error()
		}
	}
}

// SetShortcut 注册成功并保存后才释放旧组合，传入空字符串可清除绑定。
func (d *Desktop) SetShortcut(action ShortcutAction, keys string) error {
	// 单独串行处理改绑，向系统注册和释放时不能持有主线程也会使用的偏好锁。
	d.shortcutEdits.Lock()
	defer d.shortcutEdits.Unlock()
	saved := d.Preferences()
	field := saved.Shortcuts.field(action)
	if field == nil {
		return errors.New("未知的快捷键操作")
	}

	// 启动时被占用的组合仍属于原操作，允许原样重试。
	old := *field
	wasActive := old != "" && *saved.ShortcutIssues.field(action) == ""
	if old == keys && (keys == "" || wasActive) {
		return nil
	}
	for _, other := range shortcutActions {
		if keys != "" && other != action && keys == *saved.Shortcuts.field(other) {
			return errors.New("此快捷键已用于其他操作")
		}
	}
	if err := d.registerShortcut(action, keys); err != nil {
		return err
	}

	// 注册期间其他偏好可能变化，写入时只合并快捷键。
	*field = keys
	d.gate.Lock()
	next := d.prefs
	next.Shortcuts = saved.Shortcuts
	err := d.savePreferences(next)
	if err == nil {
		*d.shortcutIssues.field(action) = ""
	}
	d.gate.Unlock()

	// 写盘失败只撤销新注册，原来的快捷键继续生效。
	if err != nil {
		if keys != "" {
			mygo.GlobalShortcut.Unregister(keys)
		}
		return err
	}

	// 改绑或清除后按主线程最新的录制状态刷新菜单。
	if wasActive {
		mygo.GlobalShortcut.Unregister(old)
	}
	mygo.RunOnMain(func() { d.tray.SetMenu(d.menu(d.lastView)) })
	return nil
}

// registerShortcut 只向系统申请用户明确选定的组合，普通输入键不能单独占用。
func (d *Desktop) registerShortcut(action ShortcutAction, keys string) error {
	// 除功能键外，至少需要一个 Shift 以外的修饰键，旧配置也遵守相同规则。
	if keys == "" {
		return nil
	}
	key := keys
	hasModifier := false
	for _, modifier := range []string{"Ctrl+", "Alt+", "Shift+", "Super+"} {
		if rest, ok := strings.CutPrefix(key, modifier); ok {
			key = rest
			hasModifier = hasModifier || modifier != "Shift+"
		}
	}
	if !hasModifier && !functionKey.MatchString(key) {
		return errors.New("请搭配 Ctrl、Alt 或系统键，或使用 F1 至 F12")
	}
	if strings.Contains(key, "+") || key == "Escape" || key == "Tab" || key == "Backspace" || key == "Delete" {
		return errors.New("此按键不能用作全局快捷键")
	}

	// 系统保留和其他应用占用的组合都无法注册。
	if err := mygo.GlobalShortcut.Register(keys, func() { d.handleShortcut(action, keys) }); err != nil {
		return errors.New("此快捷键已被占用或系统不支持，请换一个组合")
	}
	return nil
}

// CaptureShortcut 在输入框聚焦期间接收已被系统拦截的本应用快捷键。
func (d *Desktop) CaptureShortcut(ctx context.Context) (string, error) {
	// 只有当前偏好设置窗口能接管快捷键，关窗、失焦或录入其他按键都会取消请求。
	var capture chan string
	mygo.RunOnMain(func() {
		if d.preferences != nil && d.preferences == mygo.CallerWindow(ctx) && ctx.Err() == nil {
			capture = make(chan string, 1)
			d.shortcutCapture = capture
		}
	})
	if capture == nil {
		return "", errors.New("快捷键录入已取消")
	}

	// 快速切换输入框时，旧请求结束不能清除新输入框的接收通道。
	defer mygo.RunOnMain(func() {
		if d.shortcutCapture == capture {
			d.shortcutCapture = nil
		}
	})
	select {
	case keys := <-capture:
		return keys, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// handleShortcut 在主线程使用按下时的录制会话，与托盘共用控制命令。
func (d *Desktop) handleShortcut(action ShortcutAction, keys string) {
	// 改绑期间新旧组合可能短暂共存，只响应已经保存的那一个。
	d.gate.Lock()
	enabled := !d.closing && *d.prefs.Shortcuts.field(action) == keys
	d.gate.Unlock()
	if !enabled {
		return
	}

	// 录入现有快捷键时只回填组合，避免误触暂停或停止。
	if d.shortcutCapture != nil && d.preferences != nil && d.preferences.IsFocused() {
		select {
		case d.shortcutCapture <- keys:
		default:
		}
		return
	}

	// 唤起面板沿用导出和录制状态检查，暂停与停止只针对当前会话。
	if action == showRecorder {
		d.showRecorder()
		return
	}
	view := d.sessions.Snapshot()
	switch action {
	case togglePause:
		if view.State == recording.Recording || view.State == recording.Paused {
			d.sessions.SetPaused(view.SessionID, view.State == recording.Recording)
		}
	case stopRecording:
		if view.CanStop() {
			go d.sessions.Stop(view.SessionID)
		}
	}
}

package host

import (
	_ "embed"
	"errors"
	"fmt"

	"github.com/egoist/mygo"

	"screen-cut/internal/recording"
)

const trayID = "screen-cut"

//go:embed tray.png
var trayIcon []byte

//go:embed recording.png
var recordingIcon []byte

// installTray 在系统就绪后创建唯一的常驻入口。
func (d *Desktop) installTray() error {
	// 保留图标原色，计时使用等宽数字以免菜单栏跳动。
	setDefaultTrayPosition()
	d.lastView = d.sessions.Snapshot()
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:              trayID,
		Icon:            trayIcon,
		IconIsTemplate:  false,
		MonospacedTitle: true,
		ToolTip:         mygo.App.Name(),
		Menu:            d.menu(d.lastView),
	})
	if err != nil {
		return err
	}
	d.tray = tray
	tray.SetAccessibilityLabel(mygo.App.Name())
	return nil
}

// menu 始终只有三个操作，录制期间在原位置提供停止按钮。
func (d *Desktop) menu(view recording.Snapshot) *mygo.Menu {
	// 停止只针对打开菜单时的会话，迟到的点击不能停止下一段录制。
	action := &mygo.MenuItem{
		ID:    "record",
		Label: "录制",
		Click: func(*mygo.MenuItem, *mygo.Window) {
			d.showRecorder()
		},
	}
	if view.State != recording.Idle {
		action.Label = "停止并保存"
		action.Click = func(*mygo.MenuItem, *mygo.Window) {
			go d.sessions.Stop(view.SessionID)
		}
		if view.State == recording.Finishing {
			action.Label = "正在保存…"
			action.Disabled = true
		}
	}

	// 退出走统一的应用收尾流程，不能通过关窗代替。
	return mygo.NewMenu([]*mygo.MenuItem{
		action,
		{
			ID:    "preferences",
			Label: "偏好设置…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				d.showPreferences()
			},
		},
		mygo.Separator(),
		{
			ID:    "quit",
			Label: "退出",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mygo.App.Quit()
			},
		},
	})
}

// updateTray 只在主线程更新菜单，独立于任何 WebView 的生命周期。
func (d *Desktop) updateTray(view recording.Snapshot) {
	// 异步进度可能迟到。菜单仅在状态切换时重建，计时取写入器时钟。
	previous := d.lastView
	if view.Sequence <= previous.Sequence {
		return
	}
	d.lastView = view
	changed := view.State != previous.State || view.SessionID != previous.SessionID
	if changed {
		d.tray.SetMenu(d.menu(view))
	}
	if view.State != recording.Idle {
		if previous.State == recording.Idle {
			_ = d.tray.SetIcon(recordingIcon, false)
		}
		seconds := view.ElapsedUs / 1_000_000
		if changed || seconds != previous.ElapsedUs/1_000_000 {
			elapsed := fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
			if seconds >= 3600 {
				elapsed = fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
			}
			d.tray.SetTitle(" " + elapsed)
			d.tray.SetToolTip("正在录制 · " + elapsed + " · " + view.Source)
		}
		return
	}

	// 无论保存是否成功，都先恢复空闲入口，失败时不打开上一份原片。
	d.tray.SetTitle("")
	d.tray.SetToolTip(mygo.App.Name())
	_ = d.tray.SetIcon(trayIcon, false)
	if view.Message != "" {
		go showIssue("录制未完成", view.Message)
		return
	}
	if view.Original == nil || view.Original.SessionID != view.SessionID {
		return
	}
	d.gate.Lock()
	closing := d.closing
	d.gate.Unlock()
	if closing {
		return
	}

	// 只有成功保存的本次原片才能触发自动剪辑，静默模式也保留异常提示。
	if d.autoEdit.Load() {
		d.showEditor()
	} else if view.Warning != "" {
		go showIssue("原片已保存", view.Warning)
	}
}

// showIssue 在没有可见窗口时仍能反馈启动失败或原片恢复位置。
func showIssue(title, detail string) {
	// 系统对话框关闭后仍保留菜单栏入口。
	_, _ = mygo.Dialog.Message(mygo.MessageOptions{
		Type:    mygo.MessageWarning,
		Title:   mygo.App.Name(),
		Message: title,
		Detail:  detail,
		Buttons: []string{"知道了"},
	})
}

// showPreferences 打开独立的偏好设置，不触发录屏权限或来源枚举。
func (d *Desktop) showPreferences() {
	// 设置与预选面板不能互相遮挡。
	if d.recorder != nil {
		d.recorder.Close()
	}
	showWindow(&d.preferences, mygo.WindowOptions{
		Title:             "偏好设置",
		URL:               "/?view=preferences",
		Width:             510,
		Height:            346,
		UseContentSize:    true,
		DisableResize:     true,
		DisableMaximize:   true,
		DisableFullScreen: true,
	})
}

// OpenEditor 允许用户从偏好设置手动剪辑最近一段已保存的录屏。
func (d *Desktop) OpenEditor() error {
	// 只打开当前可用原片，避免与刚启动的录制争用同一预览地址。
	var err error
	mygo.RunOnMain(func() {
		view := d.sessions.Snapshot()
		if view.Original == nil || view.State != recording.Idle || d.recorder != nil {
			err = errors.New("当前没有可剪辑的录屏")
			return
		}
		d.showEditor()
	})
	return err
}

// showEditor 将剪辑器作为单独的常规窗口，关闭时直接销毁播放器。
func (d *Desktop) showEditor() {
	// 不让剪辑窗口关闭后露出设置页。
	if d.preferences != nil {
		d.preferences.Close()
	}
	showWindow(&d.editor, mygo.WindowOptions{
		Title:     "剪辑录屏",
		URL:       "/?view=editor",
		Width:     880,
		Height:    720,
		MinWidth:  700,
		MinHeight: 590,
	})
}

// showWindow 复用当前打开的同类窗口，关窗后等下次主动打开再创建。
func showWindow(slot **mygo.Window, options mygo.WindowOptions) {
	// 还原最小化的窗口，不重复创建 WebView。
	if window := *slot; window != nil {
		if window.IsMinimized() {
			window.Restore()
		}
		window.Show()
		return
	}

	// 先等待网页首帧，避免深色模式下闪白或露出空白页。
	options.Hidden = true
	options.ContentProtection = true
	options.BackgroundColor = "light-dark(#f5f6f8, #191b20)"
	window := mygo.NewWindow(options)
	*slot = window
	window.OnReadyToShow(window.Show)
	window.OnClosed(func() { *slot = nil })
}

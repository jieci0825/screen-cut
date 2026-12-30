package host

import (
	_ "embed"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo"

	"screen-cut/internal/recording"
)

const trayID = "screen-cut"

// MyGo 原生菜单按内容确定宽度，在常驻菜单项右侧预留四个数字的宽度。
const trayMenuPadding = "\u2007\u2007\u2007\u2007"

// macOS 菜单沿用偏好设置中的修饰键符号和间距。
var macShortcutSymbols = strings.NewReplacer(
	"Ctrl+", "⌃ ",
	"Alt+", "⌥ ",
	"Shift+", "⇧ ",
	"Super+", "⌘ ",
)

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

// menu 在录制期间提供暂停或继续，暂停中也可以直接停止。
func (d *Desktop) menu(view recording.Snapshot) *mygo.Menu {
	// 安装期间不接收新的录制或退出命令，取消只作用于本次下载。
	if cancel := d.updates.cancelDownload; cancel != nil {
		return mygo.NewMenu([]*mygo.MenuItem{
			{
				ID:    "cancel-update",
				Label: "取消更新",
				Click: func(*mygo.MenuItem, *mygo.Window) { cancel() },
			},
		})
	}

	// 只为可用操作显示已经注册成功的快捷键。
	prefs := d.Preferences()
	var items []*mygo.MenuItem
	addAction := func(action ShortcutAction, item *mygo.MenuItem) {
		keys := *prefs.Shortcuts.field(action)
		if !item.Disabled && keys != "" && *prefs.ShortcutIssues.field(action) == "" {
			// macOS 的右对齐列也能显示小键盘组合，Windows 使用原生快捷键列。
			if runtime.GOOS == "darwin" {
				item.Badge = macShortcutSymbols.Replace(keys)
			} else {
				item.Accelerator = keys
			}
		}
		items = append(items, item)
	}

	// 空间提醒独立于录制状态，始终排在操作之前。
	if view.LowSpace {
		items = append(items, &mygo.MenuItem{
			ID:       "low-space",
			Label:    "磁盘可用空间不足 2 GB",
			Disabled: true,
		})
	}
	switch view.State {
	case recording.Idle:
		addAction(showRecorder, &mygo.MenuItem{
			ID:    "record",
			Label: "录制",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				d.showRecorder()
			},
		})
	case recording.Finishing:
		items = append(items, &mygo.MenuItem{
			ID:       "stop",
			Label:    "正在停止…",
			Disabled: true,
		})
	default:
		label := "暂停"
		switch view.State {
		case recording.Paused:
			label = "继续录制"
		case recording.Pausing:
			label = "正在暂停…"
		case recording.Resuming:
			label = "正在恢复…"
		}

		// 只控制打开菜单时的会话，迟到的点击不能影响下一次录制。
		addAction(togglePause, &mygo.MenuItem{
			ID:       "pause",
			Label:    label,
			Disabled: view.State != recording.Recording && view.State != recording.Paused,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				d.sessions.SetPaused(view.SessionID, view.State == recording.Recording)
			},
		})
		addAction(stopRecording, &mygo.MenuItem{
			ID:    "stop",
			Label: "停止",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go d.sessions.Stop(view.SessionID)
			},
		})
	}

	// 手动检查和后台检查共用同一个请求，录制时不弹出更新提示。
	items = append(items, &mygo.MenuItem{
		ID:    "preferences",
		Label: "偏好设置",
		Badge: trayMenuPadding,
		Click: func(*mygo.MenuItem, *mygo.Window) {
			d.showPreferences()
		},
	})
	if runtime.GOOS == "darwin" {
		label := "检查更新…"
		if d.updates.checking {
			label = "正在检查更新…"
		} else if d.updates.pending != nil {
			label = "有新版本，空闲后提醒"
		}
		items = append(items, &mygo.MenuItem{
			ID:       "check-updates",
			Label:    label,
			Disabled: d.updates.checking || view.State != recording.Idle,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				d.checkForUpdates(true)
			},
		})
	}

	// 退出走统一的应用收尾流程，不能通过关窗代替。
	return mygo.NewMenu(append(items,
		mygo.Separator(),
		&mygo.MenuItem{
			ID:    "quit",
			Label: "退出",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				mygo.App.Quit()
			},
		},
	))
}

// trayTime 在超过一小时后才显示小时位，定时目标与已录时长格式一致。
func trayTime(seconds int64) string {
	// 常规短录屏节省菜单栏宽度。
	if seconds < 3600 {
		return fmt.Sprintf("%02d:%02d", seconds/60, seconds%60)
	}
	return fmt.Sprintf("%02d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
}

// updateTray 只在主线程更新菜单，独立于任何 WebView 的生命周期。
func (d *Desktop) updateTray(view recording.Snapshot) {
	// 异步进度可能迟到。仅在状态或空间提醒改变时重建菜单。
	previous := d.lastView
	if view.Sequence <= previous.Sequence {
		return
	}
	d.lastView = view
	changed := view.State != previous.State || view.SessionID != previous.SessionID
	spaceChanged := view.LowSpace != previous.LowSpace
	if changed || spaceChanged {
		d.tray.SetMenu(d.menu(view))

		// 首帧写入后才记住录制选择并提示开始，暂停后继续不会重复触发。
		started := view.State == recording.Recording &&
			(previous.State == recording.Starting || previous.SessionID != view.SessionID)
		if started {
			if d.Preferences().PlaySound {
				recordingStartSound.Play()
			}
			if err := d.rememberRecording(view.Options); err != nil {
				go showIssue("无法记住本次录制设置", err.Error())
			}
		}
	}
	if view.State != recording.Idle {
		if previous.State == recording.Idle {
			_ = d.tray.SetIcon(recordingIcon, false)
		}
		seconds := view.ElapsedUs / 1_000_000
		if changed || spaceChanged || seconds != previous.ElapsedUs/1_000_000 {
			elapsed := trayTime(seconds)
			// 暂停时在菜单栏直接标明状态，托盘提示也显示冻结的时长。
			title, status := elapsed, "正在录制"
			switch view.State {
			case recording.Paused, recording.Resuming:
				status = "已暂停"
				title = status + " " + elapsed
			case recording.Finishing:
				status = "正在停止"
			}
			// macOS 直接标在计时旁，Windows 在托盘提示和菜单中显示。
			if view.LowSpace {
				title = "空间不足 " + title
				status = "磁盘空间不足 · " + status
			}
			d.tray.SetTitle(" " + title)
			if limit := view.Options.Settings.DurationSeconds; limit > 0 {
				elapsed = "已录 " + elapsed + " / 目标 " + trayTime(int64(limit))
			}
			d.tray.SetToolTip(status + " · " + elapsed + " · " + view.Source)
			d.tray.SetAccessibilityLabel(mygo.App.Name() + " · " + status + " · " + elapsed)
		}
		return
	}

	// 无论保存是否成功，都先恢复空闲入口，失败时不打开上一份原片。
	d.tray.SetTitle("")
	d.tray.SetToolTip(mygo.App.Name())
	d.tray.SetAccessibilityLabel(mygo.App.Name())
	_ = d.tray.SetIcon(trayIcon, false)
	if view.Message != "" {
		go showIssue("录制未完成", view.Message)
		return
	}
	// 每次录制只处理一次成功提交的原片，取消或失败时跳过上一份录屏。
	if !changed || view.Original == nil || view.Original.SessionID != view.SessionID {
		return
	}
	d.gate.Lock()
	closing := d.closing
	playSound := d.prefs.PlaySound
	action := d.prefs.CompletionAction
	d.gate.Unlock()
	if closing {
		return
	}

	// 手动停止和定时停止都在原片保存成功后提示一次。
	if playSound {
		recordingStopSound.Play()
	}

	// 剪辑窗口自行展示录制警告，文件校验和系统操作放到后台执行。
	if action == openEditor {
		d.showEditor()
		return
	}
	go d.handleSavedRecording(view, action)
}

// handleSavedRecording 在不打开剪辑窗口时执行文件操作并报告异常。
func (d *Desktop) handleSavedRecording(view recording.Snapshot, action CompletionAction) {
	// 用本次原片的标识复用剪辑窗口的文件校验，避免误用其他录屏。
	var err error
	switch action {
	case revealInFolder:
		if err = d.Reveal(view.Original.ID); err != nil {
			err = fmt.Errorf("无法在文件夹中显示录屏：%w", err)
		}
	case copyToClipboard:
		err = d.CopyVideo(view.Original.ID)
	}

	// 文件操作失败不影响已保存的原片，录制警告一并提示。
	if view.Warning != "" {
		err = errors.Join(errors.New(view.Warning), err)
	}
	if err != nil {
		showIssue("原片已保存", err.Error())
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
	// 先退出覆盖桌面的预选层，确保能操作偏好设置。
	if d.recorder != nil {
		d.recorder.Close()
	}
	showWindow(&d.preferences, mygo.WindowOptions{
		Title:             "偏好设置",
		URL:               "/?view=preferences",
		Width:             800,
		Height:            580,
		UseContentSize:    true,
		DisableResize:     true,
		DisableMaximize:   true,
		DisableFullScreen: true,
	})
}

// showEditor 将剪辑器作为单独的常规窗口，关闭时直接销毁播放器。
func (d *Desktop) showEditor() {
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
	options.BackgroundColor = "light-dark(#f5f6f8, #191b20)"
	window := mygo.NewWindow(options)
	*slot = window
	window.OnReadyToShow(window.Show)
	window.OnClosed(func() { *slot = nil })
}

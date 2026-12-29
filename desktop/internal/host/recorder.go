package host

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/egoist/mygo"

	"screen-cut/internal/recording"
	"screen-cut/modules/capture"
)

// Catalog 的所有来源都用临时 ID，显示器的系统句柄不进入页面。
type Catalog struct {
	Granted       bool             `json:"granted"`
	CanHideCursor bool             `json:"canHideCursor"`
	SupportsAudio bool             `json:"supportsAudio"`
	DisplayID     string           `json:"displayId"`
	Displays      []capture.Source `json:"displays"`
	Windows       []capture.Source `json:"windows"`
}

// showRecorder 在点击菜单的显示器上打开透明预选层，不创建普通主窗口。
func (d *Desktop) showRecorder() {
	// 导出完成前不能替换原片。重复点击时只唤起已有面板。
	if d.sessions.Snapshot().State != recording.Idle {
		return
	}
	if d.exports.Snapshot().State == "running" {
		go showIssue("正在导出", "请等待当前导出完成再开始录制。")
		return
	}
	if d.recorder != nil {
		d.recorder.Show()
		return
	}
	if d.preferences != nil {
		d.preferences.Close()
	}

	// 取消预选时恢复尚未导出的剪辑选段，只有确认录制才关闭剪辑器。
	restoreEditor := d.editor != nil && d.editor.IsVisible() && !d.editor.IsMinimized()
	if restoreEditor {
		d.editor.Hide()
	}

	// 使用屏幕完整边界，不能扣除菜单栏和 Dock，否则选区坐标会偏移。
	d.display = mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	bounds := d.display.Bounds
	panel := mygo.NewWindow(mygo.WindowOptions{
		Title:             "录制",
		URL:               "/?view=recorder",
		Panel:             true,
		Hidden:            true,
		Transparent:       true,
		Frameless:         true,
		DisableShadow:     true,
		DisableResize:     true,
		DisableMove:       true,
		ContentProtection: true,
		Width:             bounds.Width,
		Height:            bounds.Height,
		Position: &mygo.Point{
			X: bounds.X,
			Y: bounds.Y,
		},
	})
	d.recorder = panel
	panel.OnReadyToShow(func() {
		if d.recorder == panel {
			positionPanel(panel, d.display.Bounds)
			panel.Show()
		}
	})

	panel.OnClose(func(event *mygo.CloseEvent) {
		// 退出应用和开始录制都不需要恢复旧窗口。
		if restoreEditor && d.editor != nil && !event.Quitting {
			d.editor.Show()
		}
	})
	panel.OnClosed(func() {
		d.recorder = nil
		d.catalog = capture.Catalog{}
	})
}

// displaysChanged 目标屏幕断开、旋转或改变缩放时，取消预选或结束屏幕录制。
func (d *Desktop) displaysChanged() {
	// 其他显示器或 Dock 的变化不会影响当前选区。
	if d.displayAvailable() {
		return
	}
	if d.recorder != nil {
		d.recorder.Close()
		return
	}

	// 独立窗口不受显示器切换影响，屏幕录制与系统中断走同一收尾流程。
	view := d.sessions.Snapshot()
	if view.Options.Mode != "window" && (view.State == recording.Starting || view.State == recording.Recording) {
		d.sessions.Update(view.SessionID, recording.Stats{}, "目标显示器已变更，录制已停止。", "")
	}
}

// displayAvailable 比较包含原点和缩放在内的完整桌面位置。
func (d *Desktop) displayAvailable() bool {
	// 名称相同的显示器也只按系统标识匹配。
	for _, screen := range mygo.Screen.Displays() {
		if screen.ID == d.display.ID && screen.Bounds == d.display.Bounds &&
			screen.ScaleFactor == d.display.ScaleFactor && screen.Rotation == d.display.Rotation {
			return true
		}
	}
	return false
}

// Sources 读取实际可用的显示器和窗口，不向页面暴露系统标识。
func (d *Desktop) Sources(ctx context.Context) (Catalog, error) {
	// 原生端会在每次枚举时作废旧引用。
	if d.loadErr != nil {
		return Catalog{}, d.loadErr
	}
	native, err := d.native.Sources(ctx)
	if err != nil {
		return Catalog{}, err
	}
	result := Catalog{
		Granted:       native.Granted,
		CanHideCursor: native.CanHideCursor,
		SupportsAudio: native.SupportsAudio,
		Windows:       native.Windows,
	}

	// 丢弃已经关闭的面板发起的请求，绝不默认选中另一块显示器。
	mygo.RunOnMain(func() {
		if d.recorder == nil || d.recorder != mygo.CallerWindow(ctx) || ctx.Err() != nil {
			err = errors.New("预选面板已关闭")
			return
		}
		d.catalog = native
		for _, display := range native.Displays {
			result.Displays = append(result.Displays, display.Source)
			if display.SystemID == d.display.ID {
				result.DisplayID = display.Source.ID
			}
		}
	})
	return result, err
}

// SelectDisplay 将预选面板移动到刚刚枚举的目标屏幕。
func (d *Desktop) SelectDisplay(ctx context.Context, id string) error {
	// 只接受当前面板持有的临时引用，不能由页面指定任意桌面坐标。
	err := errors.New("显示器已变更，请刷新后重新选择")
	mygo.RunOnMain(func() {
		if d.recorder == nil || d.recorder != mygo.CallerWindow(ctx) {
			return
		}
		for _, item := range d.catalog.Displays {
			if item.Source.ID != id {
				continue
			}
			for _, screen := range mygo.Screen.Displays() {
				if screen.ID == item.SystemID {
					d.display = screen
					positionPanel(d.recorder, screen.Bounds)
					err = nil
					return
				}
			}
		}
	})
	return err
}

// RequestAccess 只在用户主动点击后申请权限，拒绝时让出桌面给系统设置。
func (d *Desktop) RequestAccess(ctx context.Context) error {
	// 授权弹窗不能被全屏预选层挡住。
	if d.loadErr != nil {
		return d.loadErr
	}
	if runtime.GOOS == "darwin" {
		panel := mygo.CallerWindow(ctx)
		if panel == nil || ctx.Err() != nil {
			return errors.New("预选面板已关闭")
		}
		panel.Hide()
		if !d.native.RequestAccess() {
			if err := mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"); err != nil {
				panel.Show()
				return err
			}
			panel.Close()
			return nil
		}
		panel.Show()
	}
	return nil
}

// Start 校验本次预选，在原生采集前移除面板。之后由宿主持有录制会话。
func (d *Desktop) Start(ctx context.Context, options recording.StartOptions) error {
	// 按窗口顺序执行，关闭或取消预选后不再受理旧页面的开始请求。
	var err error
	mygo.RunOnMain(func() {
		if d.recorder == nil || d.recorder != mygo.CallerWindow(ctx) || ctx.Err() != nil {
			err = errors.New("预选面板已关闭")
			return
		}
		name, issue := d.sourceName(options)
		if issue != nil {
			err = issue
			return
		}

		// 退出和成品提交与启动互斥。校验失败保留面板，便于直接修正选项。
		d.gate.Lock()
		defer d.gate.Unlock()
		if d.closing || d.exports.Snapshot().State == "running" {
			err = errors.New("请等待当前任务结束")
			return
		}
		d.recorder.Hide()
		if _, err = d.sessions.Start(options, name); err != nil {
			d.recorder.Show()
			return
		}

		// 关闭旧播放器，防止它的声音混入新录制。
		if d.editor != nil {
			d.editor.Close()
		}
		d.recorder.Close()
	})
	return err
}

// sourceName 核对来源与模式，不以全屏代替无效选区或已经关闭的窗口。
func (d *Desktop) sourceName(options recording.StartOptions) (string, error) {
	// 不支持的录制选项必须在采集之前拒绝。
	if !d.catalog.Granted {
		return "", errors.New("请先允许屏幕录制")
	}
	if options.HideCursor && !d.catalog.CanHideCursor {
		return "", errors.New("当前系统不支持隐藏鼠标指针")
	}
	if !d.catalog.SupportsAudio && (options.SystemAudio || options.Microphone) {
		return "", errors.New("当前平台暂不支持录制声音")
	}
	if options.Mode == "window" {
		for _, window := range d.catalog.Windows {
			if window.ID == options.SourceID {
				return window.Name, nil
			}
		}
		return "", errors.New("窗口列表已更新，请重新选择")
	}
	if options.ShowKeys {
		return "", errors.New("捕捉键盘事件目前仅支持指定窗口")
	}

	// 校验显示器引用和选区边界，减法比较避免极大坐标相加溢出。
	for _, display := range d.catalog.Displays {
		screen := display.Source
		if screen.ID != options.SourceID || display.SystemID != d.display.ID || !d.displayAvailable() {
			continue
		}
		switch options.Mode {
		case "display":
			return "全屏 · " + screen.Name, nil
		case "region":
			r := options.Region
			if r.X < 0 || r.Y < 0 || r.Width < 32 || r.Height < 32 ||
				r.X > screen.Width-r.Width || r.Y > screen.Height-r.Height {
				return "", errors.New("请在屏幕内选择至少 32 × 32 的区域")
			}
			return fmt.Sprintf("选区 · %s · %d × %d", screen.Name, r.Width, r.Height), nil
		}
	}
	return "", errors.New("显示器已变更，请重新选择")
}

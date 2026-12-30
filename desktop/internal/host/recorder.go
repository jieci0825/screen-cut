package host

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/egoist/mygo"

	"screen-cut/internal/recording"
	"screen-cut/modules/capture"
)

var countdownChanged = mygo.NewEvent[int]("countdown:changed")

// DisplaySource 只在原显示器上提供可恢复的选区。
type DisplaySource struct {
	capture.Source
	LastRegion *recording.Region `json:"lastRegion"`
}

// Catalog 的所有来源都用临时 ID，显示器的系统句柄不进入页面。
type Catalog struct {
	Granted       bool             `json:"granted"`
	CanHideCursor bool             `json:"canHideCursor"`
	SupportsAudio bool             `json:"supportsAudio"`
	MaxEdge       int              `json:"maxEdge"`
	MaxPixels     int              `json:"maxPixels"`
	DisplayID     string           `json:"displayId"`
	Displays      []DisplaySource  `json:"displays"`
	Windows       []capture.Source `json:"windows"`
}

// showRecorder 在点击菜单的显示器上打开透明预选层，不创建普通主窗口。
func (d *Desktop) showRecorder() {
	// 导出完成前不能替换原片。重复点击时只唤起已有面板。
	if d.updates.cancelDownload != nil || d.sessions.Snapshot().State != recording.Idle {
		return
	}
	if d.exports.Snapshot().State == "running" {
		go showIssue("正在导出", "请等待当前导出完成再开始录制。")
		return
	}
	if d.recorder != nil {
		if d.cancelCountdown == nil || d.recorder.IsVisible() {
			d.recorder.Show()
		}
		return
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
		Title:         "录制",
		URL:           "/?view=recorder",
		Panel:         true,
		Hidden:        true,
		Transparent:   true,
		Frameless:     true,
		DisableShadow: true,
		DisableResize: true,
		DisableMove:   true,
		Width:         bounds.Width,
		Height:        bounds.Height,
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
		// 打开偏好设置、关闭预选或断开显示器都会取消尚未开始的录制。
		if d.cancelCountdown != nil {
			d.cancelCountdown()
			d.cancelCountdown = nil
		}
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
	if view.Options.Mode != "window" && view.CanStop() {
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
		MaxEdge:       native.MaxEdge,
		MaxPixels:     native.MaxPixels,
		Windows:       native.Windows,
	}

	// 丢弃已经关闭的面板发起的请求，绝不默认选中另一块显示器。
	mygo.RunOnMain(func() {
		if d.recorder == nil || d.recorder != mygo.CallerWindow(ctx) || ctx.Err() != nil {
			err = errors.New("预选面板已关闭")
			return
		}
		// 每次枚举都重新匹配显示器，分辨率改变后越界的选区需要重新框选。
		d.catalog = native
		d.gate.Lock()
		last := d.prefs.LastRegion
		d.gate.Unlock()
		for _, display := range native.Displays {
			screen := DisplaySource{Source: display.Source}
			if last.DisplayID == display.SystemID && validRegion(last.Region, display.Source) {
				screen.LastRegion = &last.Region
			}
			result.Displays = append(result.Displays, screen)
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

// Start 固定本次选项，授权和倒计时完成后才创建录制会话。
func (d *Desktop) Start(ctx context.Context, options recording.StartOptions) error {
	// 同一预选窗口只允许一个开始请求，参数错误时保留用户已选的目标。
	if options.Settings != options.Settings.Normalized() {
		return errors.New("录制参数无效，请检查时长、帧率和画质")
	}
	panel := mygo.CallerWindow(ctx)
	waiting, cancel := context.WithCancel(ctx)
	defer cancel()
	var err error
	mygo.RunOnMain(func() {
		if panel == nil || d.recorder != panel || ctx.Err() != nil {
			err = errors.New("预选面板已关闭")
			return
		}
		if d.cancelCountdown != nil {
			err = errors.New("正在准备录制")
			return
		}
		if _, err = d.sourceName(options); err != nil {
			return
		}
		d.cancelCountdown = cancel
		panel.Hide()
	})
	if err != nil {
		return err
	}

	// 同时固定保存位置、命名规则和输入效果，倒计时期间的修改留到下次录制。
	prefs := d.Preferences()
	options.Files = prefs.Files
	options.Effects = prefs.Effects
	if options.Files.WarnLowSpace {
		directory := options.Files.Directory(prefs.Directory, time.Now())
		var ok bool
		ok, err = confirmSpace(waiting, nil, directory, "录制")
		if !ok {
			cancel()
		}
	}

	// 授权弹窗和等待都在预选阶段完成，期间不占用主线程或应用锁。
	if waiting.Err() == nil && (options.ShowKeys || options.Microphone) {
		err = d.native.PrepareAccess(waiting, options.ShowKeys, options.Microphone)
	}
	if err == nil && options.Settings.CountdownSeconds > 0 && waiting.Err() == nil {
		err = d.countdown(waiting, panel, options.Settings.CountdownSeconds)
	}

	// 取消和到零在同一条主线程上决定先后，关窗后不操作新打开的面板。
	mygo.RunOnMain(func() {
		if d.recorder != panel || d.cancelCountdown == nil {
			return
		}
		d.cancelCountdown = nil
		if waiting.Err() == nil && err == nil {
			err = d.beginRecording(options, prefs.Directory)
			if err == nil {
				return
			}
		}
		// 取消时先收起小浮层，再恢复整屏交互范围。
		panel.Hide()
		positionPanel(panel, d.display.Bounds)
		panel.Show()
	})
	return err
}

// countdown 只在目标屏幕中间保留小浮层，让用户可以操作其他窗口。
func (d *Desktop) countdown(ctx context.Context, panel *mygo.Window, seconds int) error {
	// 复用预选页面，取消时不需要重新枚举来源或恢复临时参数。
	if err := countdownChanged.Emit(panel, seconds); err != nil {
		return err
	}
	mygo.RunOnMain(func() {
		if ctx.Err() != nil || d.recorder != panel {
			return
		}
		bounds := d.display.Bounds
		const width, height = 164, 156
		positionPanel(panel, mygo.Rectangle{
			X:      bounds.X + (bounds.Width-width)/2,
			Y:      bounds.Y + (bounds.Height-height)/2,
			Width:  width,
			Height: height,
		})
		panel.Show()
	})

	// 每个数字只发送给当前面板，页面关闭或取消时立即结束等待。
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for remaining := seconds - 1; remaining >= 0; remaining-- {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		if remaining > 0 {
			if err := countdownChanged.Emit(panel, remaining); err != nil {
				return err
			}
		}
	}
	return nil
}

// CancelCountdown 取消当前面板的倒计时，已启动的会话不受影响。
func (d *Desktop) CancelCountdown(ctx context.Context) {
	// 迟到的取消命令不能作用于另一扇窗口。
	mygo.RunOnMain(func() {
		if d.recorder == mygo.CallerWindow(ctx) && d.cancelCountdown != nil {
			d.cancelCountdown()
		}
	})
}

// beginRecording 在主线程复核预选，移除浮层后由后台会话接管。
func (d *Desktop) beginRecording(options recording.StartOptions, directory string) error {
	// 倒计时期间屏幕和导出状态都可能改变。
	name, err := d.sourceName(options)
	if err != nil {
		return err
	}
	d.gate.Lock()
	defer d.gate.Unlock()
	if d.closing || d.exports.Snapshot().State == "running" {
		return errors.New("请等待当前任务结束")
	}
	d.recorder.Hide()
	if !d.catalog.CanHideCursor {
		// 旧系统无法去掉画面里的原指针，保持原大小以免出现双指针。
		options.Effects.PointerSize = 100
	}
	if _, err = d.sessions.Start(options, name, directory); err != nil {
		return err
	}

	// 关闭旧播放器，防止它的声音混入新录制。
	if d.editor != nil {
		d.editor.Close()
	}
	d.recorder.Close()
	return nil
}

// validRegion 为恢复选区和开始录制共用同一套尺寸与边界限制。
func validRegion(r recording.Region, screen capture.Source) bool {
	// 采用减法检查右下角，避免极大坐标相加溢出。
	return r.X >= 0 && r.Y >= 0 && r.Width >= 32 && r.Height >= 32 &&
		r.X <= screen.Width-r.Width && r.Y <= screen.Height-r.Height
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

	// 校验显示器引用和选区边界。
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
			if !validRegion(r, screen) {
				return "", errors.New("请在屏幕内选择至少 32 × 32 的区域")
			}
			return fmt.Sprintf("选区 · %s · %d × %d", screen.Name, r.Width, r.Height), nil
		}
	}
	return "", errors.New("显示器已变更，请重新选择")
}

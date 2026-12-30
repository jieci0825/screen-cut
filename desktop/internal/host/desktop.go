// Package host 负责 MyGo 绑定、平台适配、文件选择和退出协调。
package host

import (
	"io"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/protocol"

	"screen-cut/internal/export"
	"screen-cut/internal/project"
	"screen-cut/internal/recording"
	"screen-cut/modules/capture"
)

var recordingChanged = mygo.NewEvent[recording.Snapshot]("recording:changed")
var exportChanged = mygo.NewEvent[export.JobSnapshot]("export:changed")

// Desktop 只导出页面可执行的命令，原生模块和文件路径均由宿主持有。
type Desktop struct {
	native           capture.Engine
	loadErr          error
	subscription     io.Closer
	sessions         *recording.Controller
	exports          *export.Manager
	defaultDirectory string
	gate             sync.Mutex
	closing          bool
	readyToQuit      atomic.Bool
	settingsPath     string
	prefs            preferencesFile
	shortcutEdits    sync.Mutex
	shortcutIssues   Shortcuts

	// 窗口、菜单、当前预选和快捷键录入只在主线程访问。
	tray            *mygo.Tray
	recorder        *mygo.Window
	cancelCountdown func()
	preferences     *mygo.Window
	shortcutCapture chan string
	editor          *mygo.Window
	display         mygo.Display
	catalog         capture.Catalog
	lastView        recording.Snapshot
	updates         updateState
}

// Initialize 在创建窗口前注册只读媒体协议并连接原生通知。
func Initialize(d *Desktop) error {
	// 系统路径可能被用户重定向，不能由前端拼接。
	videos, err := mygo.App.Path(mygo.PathVideos)
	if err != nil {
		return err
	}
	data, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return err
	}
	resources, err := mygo.App.Path(mygo.PathResources)
	if err != nil {
		return err
	}

	// 生成接口与业务包的依赖关系限定在适配器。
	d.defaultDirectory = filepath.Join(videos, "Screen Cut")
	d.settingsPath = filepath.Join(data, "preferences.json")
	d.loadPreferences()
	d.native, d.loadErr = capture.NewEngine()
	adapter := engine{native: d.native}
	d.sessions = recording.New(adapter, project.Store{
		Projects: filepath.Join(data, "projects"),
	}, func(view recording.Snapshot) {
		_ = recordingChanged.Broadcast(view)
		// 会话循环不可等待主线程。原生菜单的回调也可能正在读取会话。
		go mygo.RunOnMain(func() { d.updateTray(view) })
	})
	d.exports = &export.Manager{
		Binary:  filepath.Join(resources, "bin", "ffmpeg"),
		Inspect: adapter.Inspect,
		Emit: func(view export.JobSnapshot) {
			_ = exportChanged.Broadcast(view)
		},
	}
	if d.loadErr == nil {
		d.subscription = d.native.Subscribe(func(update capture.Update) {
			d.sessions.Update(update.SessionID, recording.Stats(update.Stats), update.Interruption, update.Warning)
		})
	}
	if err := protocol.HandleFunc("recording", d.serveOriginal); err != nil {
		return err
	}
	// 预选和录制共用显示器身份，缩放变更后不可继续沿用旧范围。
	mygo.Screen.OnDisplaysChanged(d.displaysChanged)
	d.protectQuit()

	// 先恢复全局快捷键，首次创建菜单时就能排除被占用的组合。
	d.installShortcuts()
	if err := d.installTray(); err != nil {
		return err
	}
	d.startUpdater()
	return nil
}

// Recording 返回当前会话与最近一份可用原片。
func (d *Desktop) Recording() recording.Snapshot {
	// 页面先订阅再获取快照。
	return d.sessions.Snapshot()
}

// protectQuit 将退出保护放在应用上，即使没有可见窗口也能等到原片保存。
func (d *Desktop) protectQuit() {
	// 普通关窗不终止应用。显式退出先取消一次，收尾完成后再放行。
	mygo.App.OnBeforeQuit(func(event *mygo.QuitEvent) {
		if d.readyToQuit.Load() || event.SessionEnding {
			return
		}
		event.PreventDefault()
		d.gate.Lock()
		if d.closing {
			d.gate.Unlock()
			return
		}
		d.closing = true
		d.gate.Unlock()
		if d.cancelCountdown != nil {
			d.cancelCountdown()
		}

		// 共享菜单停止命令的收尾结果。保存失败时仍可查看错误并重试退出。
		go func() {
			view := d.sessions.Snapshot()
			if view.State != recording.Idle {
				if err := d.sessions.Stop(view.SessionID); err != nil {
					d.allowRetry()
					return
				}
			}
			if !d.exports.Wait() {
				d.allowRetry()
				showIssue("导出失败", d.exports.Snapshot().Message)
				return
			}
			d.finishQuit(false)
		}()
	})
}

// finishQuit 在录制和导出都已结束后释放原生订阅，再执行退出或更新重启。
func (d *Desktop) finishQuit(relaunch bool) {
	// MyGo 的重启请求一旦被退出保护拦截就会失效，调用前必须先放行。
	if d.subscription != nil {
		_ = d.subscription.Close()
	}
	d.readyToQuit.Store(true)
	if relaunch {
		mygo.App.Relaunch()
	} else {
		mygo.App.Quit()
	}
}

// allowRetry 解除失败的退出请求对后续操作的限制。
func (d *Desktop) allowRetry() {
	// 保持原有会话和结果，窗口不需要重载。
	d.gate.Lock()
	d.closing = false
	d.gate.Unlock()
}

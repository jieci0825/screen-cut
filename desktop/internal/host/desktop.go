// Package host 负责 MyGo 绑定、平台适配、文件选择和退出协调。
package host

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"runtime"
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
	native       capture.Engine
	loadErr      error
	subscription io.Closer
	sessions     *recording.Controller
	exports      *export.Manager
	videos       string
	gate         sync.Mutex
	closing      bool
	catalog      capture.Catalog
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
	d.videos = filepath.Join(videos, "Screen Cut")
	d.native, d.loadErr = capture.NewEngine()
	adapter := engine{native: d.native}
	d.sessions = recording.New(adapter, project.Store{
		Videos:   d.videos,
		Projects: filepath.Join(data, "projects"),
	}, func(view recording.Snapshot) {
		_ = recordingChanged.Broadcast(view)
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
	return protocol.HandleFunc("recording", d.serveOriginal)
}

// Sources 获取当前可录制窗口，未授权时只返回权限状态。
func (d *Desktop) Sources(ctx context.Context) (capture.Catalog, error) {
	// 加载失败仍保留窗口以便用户看到具体错误。
	if d.loadErr != nil {
		return capture.Catalog{}, d.loadErr
	}
	catalog, err := d.native.Sources(ctx)
	d.gate.Lock()
	d.catalog = catalog
	d.gate.Unlock()
	return catalog, err
}

// RequestAccess 在用户主动点击后申请权限，已拒绝时打开系统设置。
func (d *Desktop) RequestAccess() error {
	// Windows 创建捕获目标时直接由系统验证。
	if d.loadErr != nil {
		return d.loadErr
	}
	if runtime.GOOS == "darwin" && !d.native.RequestAccess() {
		return mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture")
	}
	return nil
}

// Start 只接受最近一次授权枚举返回的窗口和平台支持的录制选项。
func (d *Desktop) Start(options recording.StartOptions) (recording.Snapshot, error) {
	// 新录制不可与退出或当前成品提交竞争。
	d.gate.Lock()
	defer d.gate.Unlock()
	if d.closing || d.exports.Snapshot().State == "running" {
		return recording.Snapshot{}, errors.New("请等待当前任务结束")
	}
	if !d.catalog.Granted {
		return recording.Snapshot{}, errors.New("请先允许屏幕录制")
	}
	// 无法隐藏指针时拒绝该请求，避免在用户不知情的情况下录入鼠标。
	if options.HideCursor && !d.catalog.CanHideCursor {
		return recording.Snapshot{}, errors.New("当前系统不支持隐藏鼠标指针")
	}
	if !d.catalog.SupportsAudio && (options.SystemAudio || options.Microphone) {
		return recording.Snapshot{}, errors.New("当前平台暂不支持录制声音")
	}
	for _, window := range d.catalog.Windows {
		if window.ID == options.SourceID {
			return d.sessions.Start(options, window.Name)
		}
	}
	return recording.Snapshot{}, errors.New("窗口列表已更新，请重新选择")
}

// Stop 等待当前会话的公共收尾结果。
func (d *Desktop) Stop(sessionID string) error {
	// 控制命令始终指定会话，以免重载前的请求结束下一次录制。
	return d.sessions.Stop(sessionID)
}

// Recording 返回当前会话与最近一份可用原片。
func (d *Desktop) Recording() recording.Snapshot {
	// 页面先订阅再获取快照。
	return d.sessions.Snapshot()
}

// ProtectClose 在主线程之外等待收尾，用户仍能在界面取消耗时的导出。
func ProtectClose(d *Desktop, window *mygo.Window) {
	// 只允许收尾成功后的退出请求直接关闭窗口。
	var ready atomic.Bool
	window.OnClose(func(event *mygo.CloseEvent) {
		if ready.Load() {
			return
		}
		event.PreventDefault()
		go func() {
			d.gate.Lock()
			if d.closing {
				d.gate.Unlock()
				return
			}
			d.closing = true
			d.gate.Unlock()

			// 失败时保持窗口可见，让用户查看恢复位置并自行决定何时退出。
			view := d.sessions.Snapshot()
			if view.State != recording.Idle {
				if err := d.sessions.Stop(view.SessionID); err != nil {
					d.allowRetry()
					return
				}
			}
			if !d.exports.Wait() {
				d.allowRetry()
				return
			}
			if d.subscription != nil {
				_ = d.subscription.Close()
			}
			ready.Store(true)
			mygo.App.Quit()
		}()
	})
}

// allowRetry 解除失败的退出请求对后续操作的限制。
func (d *Desktop) allowRetry() {
	// 保持原有会话和结果，窗口不需要重载。
	d.gate.Lock()
	d.closing = false
	d.gate.Unlock()
}

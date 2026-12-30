package host

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"screen-cut/internal/recording"
)

// updateState 只在主线程读写，后台任务只持有自己的请求和下载进度。
type updateState struct {
	timer          *time.Timer
	checking       bool
	pending        *mygo.Update
	cancelDownload context.CancelFunc
}

// startUpdater 在菜单栏入口可用后确认新版已启动，避免无窗口应用被误判为启动失败。
func (d *Desktop) startUpdater() {
	// 开发版不访问发布仓库，也不替换调试中的应用。
	if runtime.GOOS != "darwin" || mygo.IsDev() {
		return
	}
	mygo.Updater.ConfirmStart()
	if version := mygo.Updater.RolledBack(); version != "" {
		go showIssue("已恢复到上一版本", "Screen Cut "+version+" 未能正常启动，已自动恢复。")
	}

	// 首次检查让出启动阶段，后续检查和推迟的提示共用一个定时器。
	d.updates.timer = time.AfterFunc(10*time.Second, func() {
		mygo.RunOnMain(func() { d.checkForUpdates(false) })
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { d.updates.timer.Stop() })
}

// checkForUpdates 合并重复点击，已有待提示的新版本时不重新请求 GitHub。
func (d *Desktop) checkForUpdates(manual bool) {
	// 即使菜单刚被替换，旧菜单的点击也不能启动第二次下载。
	u := &d.updates
	if u.checking || u.cancelDownload != nil {
		return
	}
	if u.timer == nil {
		go showIssue("开发版无法更新", "请在安装后的正式版中检查更新。")
		return
	}
	u.timer.Reset(24 * time.Hour)
	if u.pending != nil {
		d.offerUpdate(manual)
		return
	}

	// 网络请求不占用主线程，手动检查时才报告无更新或失败。
	u.checking = true
	d.tray.SetMenu(d.menu(d.lastView))
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		next, err := mygo.Updater.Check(ctx)
		cancel()
		mygo.RunOnMain(func() {
			u.checking = false
			u.pending = next
			d.tray.SetMenu(d.menu(d.lastView))
			if next != nil {
				d.offerUpdate(manual)
			} else if manual && d.updateReady(false) {
				showCheckResult(err)
			}
		})
	}()
}

// showCheckResult 向主动检查的用户说明当前版本或检查失败的原因。
func showCheckResult(err error) {
	// 直接从只读磁盘映像启动时无法替换应用。
	if errors.Is(err, mygo.ErrUpdatesDisabled) {
		showIssue("无法在当前位置更新", "请将 Screen Cut 拖到可写的「应用程序」文件夹，重新打开后再试。")
		return
	}
	if err != nil {
		showIssue("检查更新失败", "请检查网络连接，稍后重试。\n\n"+err.Error())
		return
	}

	// 后台检查不会展示此提示。
	_, _ = mygo.Dialog.Message(mygo.MessageOptions{
		Type:    mygo.MessageInfo,
		Title:   mygo.App.Name(),
		Message: "Screen Cut " + mygo.App.Version() + " 已是最新版本",
		Buttons: []string{"知道了"},
	})
}

// updateReady 在主线程检查录制与导出，安装前用相同的锁阻止新的任务进入。
func (d *Desktop) updateReady(reserve bool) bool {
	// 预选窗口也覆盖授权和倒计时阶段，此时录制会话尚未开始。
	d.gate.Lock()
	defer d.gate.Unlock()
	if d.closing || d.recorder != nil || d.sessions.Snapshot().State != recording.Idle ||
		d.exports.Snapshot().State == "running" {
		return false
	}
	if reserve {
		d.closing = true
	}
	return true
}

// offerUpdate 在空闲时展示当前版本之后的更新说明，只有明确确认才开始安装。
func (d *Desktop) offerUpdate(manual bool) {
	// 自动提示也等剪辑窗口关闭，避免打断用户预览或调整选段。
	u := &d.updates
	if !d.updateReady(false) || (!manual && d.editor != nil) {
		u.timer.Reset(15 * time.Second)
		return
	}

	// 弹窗期间仍能收到全局快捷键，不能一直持有应用锁。
	next := u.pending
	u.pending = nil
	u.checking = true
	d.tray.SetMenu(d.menu(d.lastView))
	detail := "下载并验证成功后，Screen Cut 将自动重启。"
	if notes := strings.TrimSpace(next.Notes); notes != "" {
		// 跨多个版本的更新日志可能很长，给原生对话框的确认按钮留出空间。
		if text := []rune(notes); len(text) > 500 {
			notes = string(text[:500]) + "…"
		}
		detail = notes + "\n\n" + detail
	}
	if d.editor != nil {
		detail += "未导出的选段不会保留。"
	}
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:          mygo.MessageInfo,
		Title:         mygo.App.Name(),
		Message:       "将 Screen Cut 从 " + mygo.App.Version() + " 更新到 " + next.Version + "？",
		Detail:        detail,
		Buttons:       []string{"立即更新", "稍后再说"},
		DefaultButton: -1,
		CancelButton:  1,
	})
	u.checking = false
	defer func() { d.tray.SetMenu(d.menu(d.lastView)) }()
	if err != nil || result.Button != 0 {
		return
	}

	// 用户确认时再次核对任务，忙碌时保留版本，稍后重新询问。
	if !d.updateReady(true) {
		u.pending = next
		u.timer.Reset(15 * time.Second)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	u.cancelDownload = cancel
	d.tray.SetTitle(" 更新 0%")
	go d.installUpdate(ctx, next)
}

// installUpdate 由 MyGo 下载并校验签名，只有新版准备完毕才允许重启。
func (d *Desktop) installUpdate(ctx context.Context, next *mygo.Update) {
	// 同一百分比只更新一次菜单栏，避免下载数据块过密占用主线程。
	percent := 0
	err := next.Install(ctx, func(downloaded, total int64) {
		if total <= 0 || ctx.Err() != nil {
			return
		}
		value := int(downloaded * 100 / total)
		if value == percent {
			return
		}
		percent = value
		if value >= 100 {
			d.tray.SetTitle(" 正在验证更新…")
		} else {
			d.tray.SetTitle(fmt.Sprintf(" 更新 %d%%", value))
		}
	})
	if err == nil {
		d.finishQuit(true)
		return
	}

	// 取消或验签失败时恢复原有菜单和任务入口，继续使用当前版本。
	mygo.RunOnMain(func() {
		canceled := ctx.Err() != nil
		d.updates.cancelDownload()
		d.updates.cancelDownload = nil
		d.allowRetry()
		d.tray.SetTitle("")
		d.tray.SetMenu(d.menu(d.lastView))
		if !canceled {
			showIssue("更新失败", "当前版本仍可使用，请稍后重试。\n\n"+err.Error())
		}
	})
}

package main

import (
	"context"
	"errors"
	"log"
	"os"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/plugins/automation"

	"screen-cut/modules/capture"
)

// Recorder 只向前端开放录制控制和本次录制的文件操作。
type Recorder struct {
	engine   capture.Engine
	loadErr  error
	commands sync.Mutex
	busy     atomic.Bool
}

// Sources 枚举当前平台可以录制的内容。
func (r *Recorder) Sources(ctx context.Context) (capture.Catalog, error) {
	// 未接入采集的系统也能启动共用界面。
	if r.loadErr != nil {
		return capture.Catalog{}, r.loadErr
	}
	return r.engine.Sources(ctx)
}

// RequestAccess 请求系统权限，已拒绝时打开对应设置。
func (r *Recorder) RequestAccess() error {
	// 只有用户点击授权时才进入系统权限流程。
	if r.loadErr != nil {
		return r.loadErr
	}
	if !r.engine.RequestAccess() {
		return mygo.Shell.OpenExternal("x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture")
	}
	return nil
}

// PickRegion 在指定显示器上启动框选工具。
func (r *Recorder) PickRegion(ctx context.Context, displayID int) (capture.Region, error) {
	// 取消框选会得到空矩形，前端保留之前的选择。
	if r.loadErr != nil {
		return capture.Region{}, r.loadErr
	}
	return r.engine.PickRegion(ctx, displayID)
}

// Start 串行化启动与停止，避免窗口关闭时文件尚未创建。
func (r *Recorder) Start(options capture.Options) (capture.Report, error) {
	// 在系统返回首个结果之前也需要拦截退出。
	r.commands.Lock()
	defer r.commands.Unlock()
	if r.loadErr != nil {
		return capture.Report{}, r.loadErr
	}
	if r.engine.Status().Active {
		return capture.Report{}, errors.New("已有录制在进行")
	}
	r.busy.Store(true)

	// 录制的生命周期与页面的一次请求无关。
	result, err := r.engine.Start(context.Background(), options)
	r.busy.Store(err == nil && result.Active)
	return result, err
}

// Stop 在系统写完视频索引后才允许退出。
func (r *Recorder) Stop() (capture.Report, error) {
	// 与启动命令共用同一把锁，等待正在创建的录制。
	r.commands.Lock()
	defer r.commands.Unlock()
	if r.loadErr != nil {
		return capture.Report{}, r.loadErr
	}
	defer r.busy.Store(false)
	return r.engine.Stop(context.Background())
}

// Status 获取录制进度，包括用户从系统菜单停止共享的结果。
func (r *Recorder) Status() (capture.Report, error) {
	// 状态来自原生采集端，不使用页面计时器估计文件时长。
	if r.loadErr != nil {
		return capture.Report{}, r.loadErr
	}
	return r.engine.Status(), nil
}

// OpenRecording 仅打开原生模块返回的成品或在文件夹中定位它。
func (r *Recorder) OpenRecording(reveal bool) error {
	// 不接受由网页传入的任意文件路径。
	report, err := r.Status()
	if err != nil {
		return err
	}
	if report.Active || report.File == "" {
		return errors.New("尚无可打开的录屏")
	}
	if reveal {
		return mygo.Shell.RevealItem(report.File)
	}
	return mygo.Shell.OpenPath(report.File)
}

// main 使用同一套窗口和前端入口，按平台加载原生录制模块。
func main() {
	// MyGo 生成客户端时只需要绑定接口，无需启动屏幕采集。
	recorder := &Recorder{}
	mygo.Bind(recorder)
	mygo.App.WhenReady(func() {
		// Windows 暂时保留同一个程序入口，明确显示平台限制。
		recorder.engine, recorder.loadErr = capture.NewEngine()
		if errors.Is(recorder.loadErr, errors.ErrUnsupported) {
			recorder.loadErr = errors.New("此演示版仅支持 macOS 14.4 或更新版本")
		}

		// 命令行自测只录制应用自己的合成窗口。授权入口只请求权限。
		page := "/"
		if len(os.Args) > 1 && os.Args[1] == "--self-test" {
			page = "/?self-test=1"
			if slices.Contains(os.Args, "--h264") {
				page += "&h264=1"
			}
			if slices.Contains(os.Args, "--60fps") {
				page += "&60fps=1"
			}
		} else if len(os.Args) > 1 && os.Args[1] == "--request-access" {
			page = "/?request-access=1"
		}
		window := mygo.NewWindow(mygo.WindowOptions{
			Title:           "Screen Cut",
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			TitleBarHeight:  48,
			Width:           610,
			Height:          570,
			MinWidth:        550,
			MinHeight:       540,
			BackgroundColor: "light-dark(#f6f7fa, #191b20)",
			URL:             page,
		})

		// 关闭窗口或按下退出快捷键时，先异步封装录屏，避免阻塞主线程。
		closing := false
		window.OnClose(func(e *mygo.CloseEvent) {
			if !recorder.busy.Load() {
				return
			}
			e.PreventDefault()
			if closing {
				return
			}
			closing = true
			go func() {
				if _, err := recorder.Stop(); err != nil {
					log.Printf("结束录制失败 %v", err)
				}
				mygo.App.Quit()
			}()
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

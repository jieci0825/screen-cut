package host

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"time"

	"github.com/egoist/mygo"

	"screen-cut/internal/export"
	"screen-cut/internal/project"
	"screen-cut/internal/recording"
	"screen-cut/internal/timeline"
)

// original 只允许读取当前打开的工程。
func (d *Desktop) original(id string) (*project.Original, error) {
	// 不接受网页传来的文件系统路径。
	original := d.sessions.Snapshot().Original
	if original == nil || original.ID != id {
		return nil, errors.New("录屏已切换，请重新选择片段")
	}
	return original, nil
}

// PreviewURL 返回当前系统 WebView 识别的只读媒体地址。
func (d *Desktop) PreviewURL(projectID string) (string, error) {
	// WebView2 将自定义协议映射到对应的 localhost 子域名。
	original, err := d.original(projectID)
	if err != nil {
		return "", err
	}
	base := "recording://localhost/"
	if runtime.GOOS == "windows" {
		base = "http://recording.localhost/"
	}
	return base + original.ID + ".mp4", nil
}

// serveOriginal 仅向播放器提供当前原片，按 Range 请求分段读取。
func (d *Desktop) serveOriginal(w http.ResponseWriter, r *http.Request) {
	// 比较完整媒体标识，任何额外路径均不映射到磁盘。
	original := d.sessions.Snapshot().Original
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
		original == nil || r.URL.Path != "/"+original.ID+".mp4" {
		http.NotFound(w, r)
		return
	}
	file, err := original.Open()
	if err != nil {
		http.Error(w, "原片不可用", http.StatusGone)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "recording.mp4", time.Time{}, file)
}

// PlanClip 使用当前原片长度校验播放器选区。
func (d *Desktop) PlanClip(projectID string, selection timeline.Range) (timeline.OutputPlan, error) {
	// 预览和导出共用时间轴的区间规则。
	original, err := d.original(projectID)
	if err != nil {
		return timeline.OutputPlan{}, err
	}
	return timeline.Clip(original.DurationUs, selection)
}

// ExportClip 通过系统对话框选择目标目录，取消选择时不创建任务。
func (d *Desktop) ExportClip(ctx context.Context, projectID string, selection timeline.Range) (*export.JobSnapshot, error) {
	// 先校验区间，避免无效选择也弹出文件对话框。
	plan, err := d.PlanClip(projectID, selection)
	if err != nil {
		return nil, err
	}
	dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:            mygo.CallerWindow(ctx),
		Title:             "选择视频保存位置",
		ButtonLabel:       "保存到此处",
		DefaultPath:       d.videos,
		Directory:         true,
		CreateDirectories: true,
	})
	if err != nil || len(dirs) == 0 {
		return nil, err
	}

	// 对话框打开期间宿主可能已收到退出命令或切换原片。
	d.gate.Lock()
	defer d.gate.Unlock()
	if d.closing || ctx.Err() != nil || d.sessions.Snapshot().State != recording.Idle {
		return nil, errors.New("当前无法开始导出")
	}
	original, err := d.original(projectID)
	if err != nil {
		return nil, err
	}
	job, err := d.exports.Start(original, plan, dirs[0])
	return &job, err
}

// ExportStatus 获取最近一次导出进度或结果。
func (d *Desktop) ExportStatus() export.JobSnapshot {
	// 页面重载不影响后台编码。
	return d.exports.Snapshot()
}

// CancelExport 请求取消并等待 FFmpeg 退出。
func (d *Desktop) CancelExport(jobID string) error {
	// 迟到的取消请求不会影响后续任务。
	return d.exports.Cancel(jobID)
}

// Reveal 在系统文件管理器中定位原片或已完成的导出。
func (d *Desktop) Reveal(id string) error {
	// 两类文件都只能按宿主发放的标识访问。
	job := d.exports.Snapshot()
	if job.State == "completed" && job.JobID == id {
		return mygo.Shell.RevealItem(job.Path)
	}
	original, err := d.original(id)
	if err != nil {
		return err
	}
	file, err := original.Open()
	if err != nil {
		return err
	}
	file.Close()
	return mygo.Shell.RevealItem(original.Path)
}

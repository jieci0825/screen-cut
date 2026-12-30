package host

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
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

// ExportClips 将选中的片段按原片时间顺序分别保存到原片所在目录。
func (d *Desktop) ExportClips(ctx context.Context, projectID string, selections []timeline.Range) (*export.JobSnapshot, error) {
	// 先校验整个批次，不能只导出其中的有效片段。
	original, err := d.original(projectID)
	if err != nil {
		return nil, err
	}
	plans, err := timeline.Clips(original.DurationUs, selections)
	if err != nil {
		return nil, err
	}

	// 使用原片的实际目录，保留用户设置的磁盘空间提醒。
	if d.Preferences().Files.WarnLowSpace {
		ok, err := confirmSpace(ctx, mygo.CallerWindow(ctx), filepath.Dir(original.Path), "导出")
		if err != nil || !ok {
			return nil, err
		}
	}

	// 空间检查期间宿主可能已收到退出命令或切换原片。
	d.gate.Lock()
	defer d.gate.Unlock()
	if d.closing || ctx.Err() != nil || d.sessions.Snapshot().State != recording.Idle {
		return nil, errors.New("当前无法开始导出")
	}
	original, err = d.original(projectID)
	if err != nil {
		return nil, err
	}
	job, err := d.exports.Start(original, plans)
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

// videoPath 为录制完成后的系统操作校验原片身份。
func (d *Desktop) videoPath(id string) (string, error) {
	// 沿用播放器对原片的身份校验。
	original, err := d.original(id)
	if err != nil {
		return "", err
	}
	file, err := original.Open()
	if err != nil {
		return "", err
	}
	file.Close()
	return original.Path, nil
}

// Reveal 在系统文件管理器中定位原片。
func (d *Desktop) Reveal(id string) error {
	// 选中实际文件，之后修改保存位置也能找到这次录屏。
	path, err := d.videoPath(id)
	if err != nil {
		return err
	}
	return mygo.Shell.RevealItem(path)
}

// CopyVideo 将已保存的视频作为文件放到系统剪贴板。
func (d *Desktop) CopyVideo(id string) error {
	// 使用系统文件列表，支持在访达和资源管理器中直接粘贴。
	path, err := d.videoPath(id)
	if err != nil {
		return err
	}
	if err := mygo.Clipboard.WriteFiles(path); err != nil {
		return fmt.Errorf("视频已保存，复制到剪贴板失败：%w", err)
	}
	return nil
}

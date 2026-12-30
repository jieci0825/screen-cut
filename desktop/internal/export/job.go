// Package export 管理批量导出和成品提交，原片始终只读。
package export

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"screen-cut/internal/export/ffmpeg"
	"screen-cut/internal/project"
	"screen-cut/internal/timeline"
)

type JobSnapshot struct {
	Sequence  int64  `json:"sequence"`
	JobID     string `json:"jobId"`
	ProjectID string `json:"projectId"`
	State     string `json:"state"`
	ClipIndex int    `json:"clipIndex"`
	ClipCount int    `json:"clipCount"`
	Percent   int    `json:"percent"`
	ElapsedMs int64  `json:"elapsedMs"`
	Message   string `json:"message"`
}

type Manager struct {
	Binary  string
	Inspect func(string) (project.Media, error)
	Emit    func(JobSnapshot)

	mu     sync.Mutex
	view   JobSnapshot
	cancel context.CancelFunc
	done   chan struct{}
}

// Snapshot 允许重载页面恢复任务进度和最近一次结果。
func (m *Manager) Snapshot() JobSnapshot {
	// 只返回值，取消函数由宿主保管。
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.view
}

// publish 在任务锁内递增序号并发出通知。
func (m *Manager) publish() {
	// 客户端按序号剔除慢到达的响应。
	m.view.Sequence++
	m.Emit(m.view)
}

// Start 将所有片段作为一个后台任务，统一报告进度和响应取消。
func (m *Manager) Start(original *project.Original, plans []timeline.OutputPlan) (JobSnapshot, error) {
	// 一次只允许一个导出任务占用编码器。
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		return JobSnapshot{}, errors.New("已有视频正在导出")
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.done = make(chan struct{})
	m.view = JobSnapshot{
		Sequence:  m.view.Sequence,
		JobID:     rand.Text(),
		ProjectID: original.ID,
		State:     "running",
		ClipIndex: 1,
		ClipCount: len(plans),
	}
	m.publish()
	go m.run(ctx, original, plans, m.view.JobID)
	return m.view, nil
}

// Cancel 只取消指定任务，并等待子进程退出和临时文件清理。
func (m *Manager) Cancel(id string) error {
	// 释放任务锁后再等待，避免阻塞进度和最终状态写入。
	m.mu.Lock()
	if m.view.JobID != id || m.cancel == nil {
		m.mu.Unlock()
		return errors.New("该导出任务已结束")
	}
	m.cancel()
	done := m.done
	m.mu.Unlock()
	<-done
	return nil
}

// run 等所有片段编码并校验通过后，再在原片目录发布成品。
func (m *Manager) run(ctx context.Context, original *project.Original, plans []timeline.OutputPlan, id string) {
	// 整批编码期间只写临时文件，取消或编码失败后可以直接重试。
	started := time.Now()
	temps, err := m.encodeClips(ctx, original, plans, id)

	// 最后一次取消检查和改名共用同一把锁，保证取消后不再提交。
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if err == nil {
		base := strings.TrimSuffix(original.Path, filepath.Ext(original.Path))
		for i, temp := range temps {
			if err = publishClip(temp, fmt.Sprintf("%s-%02d", base, i+1)); err != nil {
				err = fmt.Errorf("已保存 %d 个片段，片段 %02d 保存失败：%w", i, i+1, err)
				temps = temps[i:]
				break
			}
		}
	}

	// 只清理本次任务尚未发布的临时文件。
	if err != nil {
		for _, temp := range temps {
			_ = os.Remove(temp)
		}
	}
	switch {
	case errors.Is(err, context.Canceled):
		m.view.State = "canceled"
	case err != nil:
		m.view.State = "failed"
		m.view.Message = err.Error()
	default:
		m.view.State = "completed"
		m.view.Percent = 100
	}
	m.view.ElapsedMs = time.Since(started).Milliseconds()
	m.cancel()
	m.cancel = nil
	m.publish()
	close(m.done)
}

// publishClip 保留片段序号，同名时沿用原片的重名后缀。
func publishClip(temp, base string) error {
	// 由文件系统判断重名，即使其他程序同时创建目标也不会覆盖。
	target := base + ".mp4"
	for n := 2; ; n++ {
		err := project.Publish(temp, target)
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		target = fmt.Sprintf("%s (%d).mp4", base, n)
	}
}

// encodeClips 串行编码并按片段时长计算整批进度，出错时返回所有待清理的路径。
func (m *Manager) encodeClips(ctx context.Context, original *project.Original, plans []timeline.OutputPlan, id string) ([]string, error) {
	// 每个片段都会单独编码，重叠的时间需要分别计入总时长。
	var totalUs, finishedUs int64
	for _, plan := range plans {
		totalUs += plan.DurationUs
	}

	// 临时文件放在原片目录，确保校验后可以在同一文件系统内改名。
	dir := filepath.Dir(original.Path)
	temps := make([]string, 0, len(plans))
	for i, plan := range plans {
		if err := ctx.Err(); err != nil {
			return temps, err
		}
		temp := filepath.Join(dir, fmt.Sprintf(".%s-%02d.export.mp4", id, i+1))
		temps = append(temps, temp)

		// 切换到下一段时立即更新序号，全部提交前进度最多为 99%。
		progress := func(percent int) {
			// FFmpeg 可能多次报告同一进度，只有可见状态变化时才通知窗口。
			overall := int((finishedUs*100 + plan.DurationUs*int64(percent)) / totalUs)
			m.mu.Lock()
			defer m.mu.Unlock()
			if m.view.ClipIndex != i+1 || overall > m.view.Percent {
				m.view.ClipIndex = i + 1
				m.view.Percent = overall
				m.publish()
			}
		}
		progress(0)
		if err := m.encode(ctx, original, plan, temp, progress); err != nil {
			return temps, fmt.Errorf("片段 %02d 导出失败：%w", i+1, err)
		}
		finishedUs += plan.DurationUs
	}
	return temps, nil
}

// exportBitrate 根据原片实际尺寸、录制档位和导出帧率计算 H.264 目标平均码率。
func exportBitrate(original *project.Original, frameRate int) int {
	// 与 Windows 录制共用 30 FPS 基准，小选区按像素数降低上限。
	pixels := original.Width * original.Height
	bitrate1080p := min(8_000_000, pixels*7)
	var bitrate int
	switch original.Resolution {
	case "720p":
		bitrate = min(5_000_000, bitrate1080p)
	case "1080p":
		bitrate = bitrate1080p
	default:
		// 超清、原画和未记录档位的旧录屏都按每像素每帧 0.15 bit 计算，以高清档码率保底。
		bitrate = max(bitrate1080p, pixels*9/2)
	}

	// 所有档位在 60 FPS 下增加一半码率，并保留小选区的导出下限。
	if frameRate == 60 {
		bitrate = bitrate * 3 / 2
	}
	return max(800_000, bitrate)
}

// encode 核对原片身份、运行编码器并复查音视频轨，视频时长误差至多一帧。
func (m *Manager) encode(ctx context.Context, original *project.Original, plan timeline.OutputPlan, temp string, progress func(int)) error {
	// 编码期间持有原片引用，并在提交前再次确认路径指向的文件未变。
	file, err := original.Open()
	if err != nil {
		return err
	}
	defer file.Close()
	// 使用录制时的目标帧率，静止画面的平均帧率和后续偏好都不影响导出。
	frameRate := original.FrameRate
	if frameRate != 60 {
		frameRate = 30
	}
	bitrate := exportBitrate(original, frameRate)
	err = ffmpeg.Encode(ctx, m.Binary, original.Path, temp, plan, frameRate, bitrate, original.HasAudio, progress)
	if err != nil {
		return err
	}

	// 验证的是实际写入的文件，失败或取消时不会发布成品。
	media, err := m.Inspect(temp)
	if err != nil {
		return err
	}
	frameUs := (1_000_000 + int64(frameRate) - 1) / int64(frameRate)
	if media.Width != original.Width || media.Height != original.Height || media.DurationUs <= 0 ||
		media.DurationUs < plan.DurationUs-frameUs || media.DurationUs > plan.DurationUs+frameUs {
		return fmt.Errorf("导出视频尺寸或时长异常，预期 %d 微秒，实际 %d 微秒", plan.DurationUs, media.DurationUs)
	}
	if original.HasAudio && !media.HasAudio {
		return errors.New("导出文件缺少原片音轨")
	}
	confirmed, err := original.Open()
	if err != nil {
		return err
	}
	return confirmed.Close()
}

// Wait 在应用退出时等待当前任务，执行期间仍可取消。
func (m *Manager) Wait() bool {
	// 已结束的任务由界面展示，不拦截用户再次退出。
	m.mu.Lock()
	if m.cancel == nil {
		m.mu.Unlock()
		return true
	}
	done := m.done
	m.mu.Unlock()
	<-done
	return m.Snapshot().State != "failed"
}

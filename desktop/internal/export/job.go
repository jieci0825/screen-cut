// Package export 管理单个导出任务和成品提交，原片始终只读。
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
	Percent   int    `json:"percent"`
	ElapsedMs int64  `json:"elapsedMs"`
	Path      string `json:"path"`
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

// Start 固定本次选择和目标目录，后台编码不依赖页面生命周期。
func (m *Manager) Start(original *project.Original, plan timeline.OutputPlan, directory string) (JobSnapshot, error) {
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
	}
	m.publish()
	go m.run(ctx, original, plan, directory, m.view.JobID)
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

// run 在宿主选定的文件夹中生成独立成品，任何失败均保留原始录屏。
func (m *Manager) run(ctx context.Context, original *project.Original, plan timeline.OutputPlan, dir, id string) {
	// 每个任务拥有独立临时文件，最终名称保留原片名称以便辨认。
	started := time.Now()
	base := strings.TrimSuffix(filepath.Base(original.Path), ".mp4")
	target := filepath.Join(dir, base+"-片段-"+id[:8]+".mp4")
	temp := filepath.Join(dir, "."+id+".export.mp4")
	err := m.encode(ctx, original, plan, temp)

	// 最后一次取消检查和改名共用同一把锁，保证取消后不再提交。
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if err == nil {
		err = project.Publish(temp, target)
	}
	if err != nil {
		_ = os.Remove(temp)
	}
	switch {
	case errors.Is(err, context.Canceled):
		m.view.State = "canceled"
	case err != nil:
		m.view.State = "failed"
		m.view.Message = err.Error()
	default:
		m.view.State = "completed"
		m.view.Path = target
		m.view.Percent = 100
	}
	m.view.ElapsedMs = time.Since(started).Milliseconds()
	m.cancel()
	m.cancel = nil
	m.publish()
	close(m.done)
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
func (m *Manager) encode(ctx context.Context, original *project.Original, plan timeline.OutputPlan, temp string) error {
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
	err = ffmpeg.Encode(ctx, m.Binary, original.Path, temp, plan, frameRate, bitrate, original.HasAudio, func(percent int) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if percent > m.view.Percent {
			m.view.Percent = percent
			m.publish()
		}
	})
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

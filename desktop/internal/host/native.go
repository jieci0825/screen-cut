package host

import (
	"context"

	"screen-cut/internal/project"
	"screen-cut/internal/recording"
	"screen-cut/modules/capture"
)

type engine struct {
	native capture.Engine
}

// Start 将宿主校验过的引用和本次临时文件交给平台。
func (e engine) Start(sessionID, path string, options recording.StartOptions) error {
	// 页面销毁只结束页面请求，后台录制由会话控制。
	return e.native.Start(context.Background(), capture.Request{
		SessionID:       sessionID,
		Mode:            options.Mode,
		SourceID:        options.SourceID,
		Region:          capture.Region(options.Region),
		Path:            path,
		HideCursor:      options.HideCursor,
		ShowKeys:        options.ShowKeys,
		SystemAudio:     options.SystemAudio,
		Microphone:      options.Microphone,
		FrameRate:       options.Settings.FrameRate,
		Resolution:      options.Settings.Resolution,
		DurationSeconds: options.Settings.DurationSeconds,
		Effects:         capture.InputEffects(options.Effects),
	})
}

// SetPaused 等待原生写入器确定暂停或继续的时间点。
func (e engine) SetPaused(sessionID string, paused bool) (recording.Stats, error) {
	// 托盘和成片共用写入器扣除停顿后的进度。
	stats, err := e.native.SetPaused(context.Background(), sessionID, paused)
	return recording.Stats(stats), err
}

// Stop 等待系统写入器完成并转换统计单位。
func (e engine) Stop(sessionID string) (recording.Stats, error) {
	// 进度和最终统计使用同一数据结构。
	stats, err := e.native.Stop(context.Background(), sessionID)
	return recording.Stats(stats), err
}

// Inspect 读取已经关闭的 MP4，不向前端暴露任意路径读取能力。
func (e engine) Inspect(path string) (project.Media, error) {
	// 录屏与导出共用平台回读接口。
	media, err := e.native.Inspect(context.Background(), path)
	return project.Media(media), err
}

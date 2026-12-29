// Package timeline 在原片的整数微秒时间轴上计算播放与导出范围。
package timeline

import "errors"

// Range 表示左闭右开的原片区间。
type Range struct {
	StartUs int64 `json:"startUs"`
	EndUs   int64 `json:"endUs"`
}

// OutputPlan 表示一个成品，本阶段只允许单个连续片段。
type OutputPlan struct {
	Segments   []Range `json:"segments"`
	DurationUs int64   `json:"durationUs"`
}

// Clip 将选区固定为预览和编码共用的输出清单。
func Clip(durationUs int64, selection Range) (OutputPlan, error) {
	// 拒绝反向、空或越界选区，避免编码器隐式截断。
	if selection.StartUs < 0 || selection.StartUs >= selection.EndUs || selection.EndUs > durationUs {
		return OutputPlan{}, errors.New("请在原片范围内选择一段视频，终点须晚于起点")
	}
	return OutputPlan{
		Segments:   []Range{selection},
		DurationUs: selection.EndUs - selection.StartUs,
	}, nil
}

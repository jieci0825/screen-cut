// Package timeline 在原片的整数微秒时间轴上计算播放与导出范围。
package timeline

import (
	"errors"
	"sort"
)

// Range 表示左闭右开的原片区间。
type Range struct {
	StartUs int64 `json:"startUs"`
	EndUs   int64 `json:"endUs"`
}

// OutputPlan 表示一个独立的 MP4 成品。
type OutputPlan struct {
	Range
	DurationUs int64
}

// Clips 校验整批选区，按原片时间为每段生成独立的输出计划。
func Clips(durationUs int64, selections []Range) ([]OutputPlan, error) {
	// 启动编码前拒绝空批次、反向和越界选区。
	if len(selections) == 0 {
		return nil, errors.New("请至少选择一个片段")
	}
	plans := make([]OutputPlan, len(selections))
	for i, selection := range selections {
		if selection.StartUs < 0 || selection.StartUs >= selection.EndUs || selection.EndUs > durationUs {
			return nil, errors.New("请在原片范围内选择片段，终点须晚于起点")
		}
		plans[i] = OutputPlan{
			Range:      selection,
			DurationUs: selection.EndUs - selection.StartUs,
		}
	}

	// 重叠片段各自保留完整范围，起点相同时沿用添加顺序。
	sort.SliceStable(plans, func(i, j int) bool {
		return plans[i].StartUs < plans[j].StartUs
	})
	return plans, nil
}

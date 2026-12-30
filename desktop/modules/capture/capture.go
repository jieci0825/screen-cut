// Package capture 定义 MyGo 的平台契约，只有原生模块可以访问系统窗口和视频帧。
package capture

import (
	"context"
	"io"
)

// Engine 将指定窗口、显示器或显示器内的选区写到宿主分配的临时文件。
//
//mygo:native
//mygo:mainthread
type Engine interface {
	// Sources 返回本次枚举有效的显示器和窗口引用。
	Sources(ctx context.Context) (Catalog, error)
	// RequestAccess 只在用户主动授权时调用。
	RequestAccess() bool
	// PrepareAccess 在倒计时前申请本次需要的按键和麦克风权限。
	PrepareAccess(ctx context.Context, showKeys, microphone bool) error
	// Subscribe 订阅首帧、进度和中断通知，回调不负责停止写入。
	Subscribe(notify func(update Update)) io.Closer
	// Start 在原生端重新校验目标和选区并启动采集。
	Start(ctx context.Context, request Request) error
	// SetPaused 在写入器切换暂停状态后返回切换时的媒体进度。
	SetPaused(ctx context.Context, sessionID string, paused bool) (Stats, error)
	// Stop 排空队列、封装文件并返回最终统计。
	Stop(ctx context.Context, sessionID string) (Stats, error)
	// Inspect 用系统媒体接口重新读取视频轨和时长。
	Inspect(ctx context.Context, path string) (Media, error)
}

// Catalog 在未授权时返回空列表。
type Catalog struct {
	Granted       bool
	CanHideCursor bool
	SupportsAudio bool
	MaxEdge       int
	MaxPixels     int
	Displays      []Display
	Windows       []Source
}

// Display 的系统标识只供宿主定位悬浮面板，页面只收到 Source。
type Display struct {
	SystemID int64
	Source   Source
}

// Source 使用桌面左上角坐标，Scale 是每个坐标单位对应的像素数。
type Source struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	X      int     `json:"x"`
	Y      int     `json:"y"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Scale  float64 `json:"scale"`
}

// Region 从选定显示器的左上角起算。
type Region struct {
	X      int
	Y      int
	Width  int
	Height int
}

// InputEffects 的尺寸按百分比传递，停留时间从松开按键时起算。
type InputEffects struct {
	ClickEffect   string
	PointerSize   int
	KeyPosition   string
	KeyContent    string
	KeyDurationMs int
	KeySize       int
}

type Request struct {
	SessionID       string
	Mode            string
	SourceID        string
	Region          Region
	Path            string
	HideCursor      bool
	ShowKeys        bool
	SystemAudio     bool
	Microphone      bool
	FrameRate       int
	Resolution      string
	DurationSeconds int
	Effects         InputEffects
}

type Update struct {
	SessionID    string
	Stats        Stats
	Interruption string
	Warning      string
}

// Stats 只计入成功写入的采集帧，静止时补的尾帧不计入更新率。
type Stats struct {
	ElapsedUs int64
	Frames    int
	Dropped   int
	MaxGapUs  int64
}

type Media struct {
	DurationUs int64
	Width      int
	Height     int
	HasAudio   bool
}

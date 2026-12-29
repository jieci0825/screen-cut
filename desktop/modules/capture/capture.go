// Package capture 定义 MyGo 的平台契约，只有原生模块可以访问系统窗口和视频帧。
package capture

import (
	"context"
	"io"
)

// Engine 将指定窗口写到宿主分配的临时文件。
//
//mygo:native
//mygo:mainthread
type Engine interface {
	// Sources 返回本次枚举有效的窗口引用。
	Sources(ctx context.Context) (Catalog, error)
	// RequestAccess 只在用户主动授权时调用。
	RequestAccess() bool
	// Subscribe 订阅首帧、进度和中断通知，回调不负责停止写入。
	Subscribe(notify func(update Update)) io.Closer
	// Start 在原生端重新校验窗口并启动采集。
	Start(ctx context.Context, request Request) error
	// Stop 排空队列、封装文件并返回最终统计。
	Stop(ctx context.Context, sessionID string) (Stats, error)
	// Inspect 用系统媒体接口重新读取视频轨和时长。
	Inspect(ctx context.Context, path string) (Media, error)
}

// Catalog 在未授权时返回空列表。
type Catalog struct {
	Granted       bool     `json:"granted"`
	CanHideCursor bool     `json:"canHideCursor"`
	SupportsAudio bool     `json:"supportsAudio"`
	Windows       []Window `json:"windows"`
}

// Window 的 ID 不包含系统句柄。
type Window struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type Request struct {
	SessionID   string
	SourceID    string
	Path        string
	HideCursor  bool
	ShowKeys    bool
	SystemAudio bool
	Microphone  bool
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

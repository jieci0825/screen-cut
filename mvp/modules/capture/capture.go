// Package capture 定义桌面录屏界面与平台实现之间的边界。视频帧始终留在原生端。
package capture

import "context"

// Engine 管理一次录制及其最后一次输出。
//
//mygo:native
//mygo:mainthread
type Engine interface {
	// Sources 读取显示器和授权后可录制的窗口。
	Sources(ctx context.Context) (Catalog, error)
	// RequestAccess 由用户发起系统录屏授权。
	RequestAccess() bool
	// PickRegion 在所选屏幕上框选矩形，取消时返回空矩形。
	PickRegion(ctx context.Context, displayID int) (Region, error)
	// Start 创建 MP4 并启动采集。
	Start(ctx context.Context, options Options) (Report, error)
	// Stop 等待最后一帧和文件索引写入完成。
	Stop(ctx context.Context) (Report, error)
	// Status 返回当前进度或最近一次录制结果。
	Status() Report
}

// Catalog 即使尚未授权也可以列出本机显示器。
type Catalog struct {
	Granted  bool     `json:"granted"`
	Displays []Source `json:"displays"`
	Windows  []Source `json:"windows"`
}

// Source 的宽高使用屏幕逻辑点，scale 表示每点对应的像素数。
type Source struct {
	ID     int     `json:"id"`
	Name   string  `json:"name"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Scale  float64 `json:"scale"`
}

// Region 的坐标相对显示器左上角，以逻辑点为单位。
type Region struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Options 指定录制对象和视频输出参数。
type Options struct {
	Mode      string `json:"mode"`
	SourceID  int    `json:"sourceId"`
	Region    Region `json:"region"`
	Codec     string `json:"codec"`
	FrameRate int    `json:"frameRate"`
}

// Report 记录实际编码尺寸、时长、文件大小和输入端背压丢帧。
type Report struct {
	Active  bool    `json:"active"`
	File    string  `json:"file"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Seconds float64 `json:"seconds"`
	Bytes   int64   `json:"bytes"`
	Frames  int     `json:"frames"`
	Dropped int     `json:"dropped"`
	Warning string  `json:"warning"`
}

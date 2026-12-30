package recording

// InputEffects 只控制视频中的显示效果，是否录入鼠标和按键由录制面板决定。
type InputEffects struct {
	ClickEffect   string `json:"clickEffect"`
	PointerSize   int    `json:"pointerSize"`
	KeyPosition   string `json:"keyPosition"`
	KeyContent    string `json:"keyContent"`
	KeyDurationMs int    `json:"keyDurationMs"`
	KeySize       int    `json:"keySize"`
}

// Normalized 兼容旧配置，指针和键帽大小以各自原有尺寸的百分比表示。
func (e InputEffects) Normalized() InputEffects {
	// 默认沿用系统指针，不额外绘制点击动画。
	if e.ClickEffect != "ripple" && e.ClickEffect != "highlight" {
		e.ClickEffect = "none"
	}
	if e.PointerSize != 150 && e.PointerSize != 200 {
		e.PointerSize = 100
	}

	// 每项独立回退，保留其他有效的显示偏好。
	if e.KeyPosition != "center" && e.KeyPosition != "right" {
		e.KeyPosition = "left"
	}
	if e.KeyContent != "combinations" {
		e.KeyContent = "all"
	}
	if e.KeyDurationMs != 500 && e.KeyDurationMs != 2000 {
		e.KeyDurationMs = 1000
	}
	if e.KeySize != 80 && e.KeySize != 120 {
		e.KeySize = 100
	}
	return e
}

// Settings 既是偏好中的默认值，也是预配置面板提交的一次性选择。
type Settings struct {
	DurationSeconds  int    `json:"durationSeconds"`
	CountdownSeconds int    `json:"countdownSeconds"`
	FrameRate        int    `json:"frameRate"`
	Resolution       string `json:"resolution"`
}

// Normalized 保留已保存的有效选项，缺失的录制偏好默认使用超清和 30 FPS。
func (s Settings) Normalized() Settings {
	// 关闭用零表示，自定义时长使用两位时、分、秒。
	if s.DurationSeconds < 0 || s.DurationSeconds >= 100*60*60 {
		s.DurationSeconds = 0
	}
	switch s.CountdownSeconds {
	case 3, 5, 10:
	default:
		s.CountdownSeconds = 0
	}

	// 旧版自动档和未知画质也使用默认档位。
	if s.FrameRate != 60 {
		s.FrameRate = 30
	}
	switch s.Resolution {
	case "720p", "1080p", "1440p", "original":
	default:
		s.Resolution = "1440p"
	}
	return s
}

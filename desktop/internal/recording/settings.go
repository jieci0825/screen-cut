package recording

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

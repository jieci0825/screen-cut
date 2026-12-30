package project

import (
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// LowSpaceBytes 以文件管理器使用的十进制单位表示 2 GB。
const LowSpaceBytes = 2_000_000_000

// FileSettings 保存用户的归档、空间提醒和原片命名偏好。
type FileSettings struct {
	GroupByDate   bool   `json:"groupByDate"`
	WarnLowSpace  bool   `json:"warnLowSpace"`
	Prefix        string `json:"prefix"`
	DateSeparator string `json:"dateSeparator"`
	TimeSeparator string `json:"timeSeparator"`
}

// DefaultFileSettings 在读取配置前提供默认值，空前缀和无分隔符都是有效选择。
func DefaultFileSettings() FileSettings {
	// 旧配置沿用原片原有的日期和时间格式。
	return FileSettings{
		WarnLowSpace:  true,
		Prefix:        "Screen Cut",
		DateSeparator: "-",
		TimeSeparator: ".",
	}
}

// Normalized 逐项修复无效的命名规则，避免配置文件中的路径字符改变保存位置。
func (f FileSettings) Normalized() FileSettings {
	// 日期和时间分别支持两种分隔符或紧凑格式。
	defaults := DefaultFileSettings()
	if f.DateSeparator != "-" && f.DateSeparator != "." && f.DateSeparator != "" {
		f.DateSeparator = defaults.DateSeparator
	}
	if f.TimeSeparator != "." && f.TimeSeparator != "-" && f.TimeSeparator != "" {
		f.TimeSeparator = defaults.TimeSeparator
	}

	// 为重名序号和片段后缀留出空间，检查完整文件名以排除隐藏文件和系统保留名。
	f.Prefix = strings.TrimSpace(f.Prefix)
	if len(f.Prefix) > 200 || strings.HasPrefix(f.Prefix, ".") ||
		strings.ContainsAny(f.Prefix, `<>:"/\|?*`) || strings.IndexFunc(f.Prefix, unicode.IsControl) >= 0 ||
		!filepath.IsLocal(f.filename(time.Time{})) {
		f.Prefix = defaults.Prefix
	}
	return f
}

// Directory 返回本次原片的保存目录，日期文件夹始终按年月日排序。
func (f FileSettings) Directory(root string, started time.Time) string {
	// 文件名格式的变化不拆分同一天的归档。
	if f.GroupByDate {
		return filepath.Join(root, started.Format("2006-01-02"))
	}
	return root
}

// filename 按开始录制的本地时间生成与设置预览一致的文件名。
func (f FileSettings) filename(started time.Time) string {
	// 空前缀不保留前导空格，日期与时间之间始终保留一个空格。
	date := strings.ReplaceAll(started.Format("2006-01-02"), "-", f.DateSeparator)
	clock := strings.ReplaceAll(started.Format("15.04.05"), ".", f.TimeSeparator)
	return strings.TrimSpace(f.Prefix+" "+date+" "+clock) + ".mp4"
}

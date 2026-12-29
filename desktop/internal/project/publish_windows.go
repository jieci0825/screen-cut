package project

import "golang.org/x/sys/windows"

// Publish 在同一目录内提交文件，已存在的目标一律保留。
func Publish(temp, target string) error {
	// 使用拒绝替换的 MoveFile，保留包含中文的完整路径。
	from, err := windows.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}

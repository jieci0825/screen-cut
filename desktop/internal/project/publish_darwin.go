package project

import "golang.org/x/sys/unix"

// Publish 在同一文件系统内原子提交，已存在的目标一律保留。
func Publish(temp, target string) error {
	// 让文件系统同时完成目标存在检查和重命名。
	return unix.RenamexNp(temp, target, unix.RENAME_EXCL)
}

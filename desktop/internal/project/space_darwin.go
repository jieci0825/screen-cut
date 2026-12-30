package project

import "golang.org/x/sys/unix"

// AvailableBytes 查询目标目录所在卷对当前用户可用的字节数。
func AvailableBytes(directory string) (uint64, error) {
	// 排除文件系统预留给特权用户的空间。
	var stat unix.Statfs_t
	if err := unix.Statfs(directory, &stat); err != nil {
		return 0, err
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}

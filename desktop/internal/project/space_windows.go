package project

import (
	"strings"

	"golang.org/x/sys/windows"
)

// AvailableBytes 查询目标目录所在卷对当前用户可用的字节数。
func AvailableBytes(directory string) (uint64, error) {
	// 网络共享根路径需要以反斜杠结束，使用调用者配额内的可用空间。
	path, err := windows.UTF16PtrFromString(strings.TrimRight(directory, `\/`) + `\`)
	if err != nil {
		return 0, err
	}
	var available uint64
	err = windows.GetDiskFreeSpaceEx(path, &available, nil, nil)
	return available, err
}

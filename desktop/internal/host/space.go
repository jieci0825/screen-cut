package host

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"screen-cut/internal/project"
)

// confirmSpace 在录制或导出前提示空间不足，取消时保留用户当前的选择。
func confirmSpace(ctx context.Context, parent *mygo.Window, directory, action string) (bool, error) {
	// 首次录制和新日期目录可能还不存在，向上查找所在卷，不提前创建文件夹。
	path := directory
	available, err := project.AvailableBytes(path)
	for errors.Is(err, os.ErrNotExist) && filepath.Dir(path) != path {
		path = filepath.Dir(path)
		available, err = project.AvailableBytes(path)
	}

	// 关闭面板后不再弹窗。无法查询容量时保留正常写入流程和具体的文件错误。
	if ctx.Err() != nil {
		return false, nil
	}
	if err != nil || available >= project.LowSpaceBytes {
		return true, nil
	}

	// 取消是默认选择，只有主动确认才继续占用磁盘。
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Parent:        parent,
		Type:          mygo.MessageWarning,
		Title:         mygo.App.Name(),
		Message:       "磁盘空间不足",
		Detail:        fmt.Sprintf("保存位置所在的磁盘仅剩 %d MB，继续%s可能导致视频无法保存。\n\n%s", available/1_000_000, action, directory),
		Buttons:       []string{"继续" + action, "取消"},
		DefaultButton: 1,
		CancelButton:  1,
	})
	return err == nil && result.Button == 0 && ctx.Err() == nil, err
}

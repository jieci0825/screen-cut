package host

import (
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

// positionPanel 让预选层覆盖菜单栏和程序坞，仍允许系统下拉菜单出现在面板前方。
func positionPanel(panel *mygo.Window, bounds mygo.Rectangle) {
	// 仅在主线程设置 NSWindow 层级，定位仍使用 MyGo 的左上角坐标。
	const statusWindowLevel = 25
	objc.ID(panel.NativeHandle()).Send(objc.RegisterName("setLevel:"), uintptr(statusWindowLevel+1))
	panel.SetBounds(bounds)
}

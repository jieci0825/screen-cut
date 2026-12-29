package host

import "github.com/egoist/mygo"

// positionPanel 将置顶工具窗口覆盖到当前显示器的整个桌面。
func positionPanel(panel *mygo.Window, bounds mygo.Rectangle) {
	// MyGo 按目标显示器的缩放比例换算窗口边界。
	panel.SetBounds(bounds)
}

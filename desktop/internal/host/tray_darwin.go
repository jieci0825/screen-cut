package host

import "github.com/ebitengine/purego/objc"

// setDefaultTrayPosition 在创建菜单栏图标前提供靠右的初始位置。
func setDefaultTrayPosition() {
	// AppKit 按图标的 autosaveName 记住用户用 ⌘ 拖动后的位置。
	defaults := objc.ID(objc.GetClass("NSUserDefaults")).Send(objc.RegisterName("standardUserDefaults"))
	key := objc.ID(objc.GetClass("NSString")).Send(objc.RegisterName("stringWithUTF8String:"), "NSStatusItem Preferred Position "+trayID)
	if defaults.Send(objc.RegisterName("objectForKey:"), key) != 0 {
		return
	}

	// 该键是 AppKit 的内部约定，0 表示优先靠右，实际顺序由系统决定。
	defaults.Send(objc.RegisterName("setInteger:forKey:"), 0, key)
}

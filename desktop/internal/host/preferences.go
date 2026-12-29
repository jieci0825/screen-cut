package host

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// Preferences 仅保存需要在没有网页窗口时生效的用户选择。
type Preferences struct {
	AutoOpenEditor bool `json:"autoOpenEditor"`
}

// loadPreferences 首次启动或文件不可读时默认静默保存。
func (d *Desktop) loadPreferences() {
	// 只有读到用户明确保存的 true 才会自动弹出剪辑窗口。
	var prefs Preferences
	if data, err := os.ReadFile(d.settingsPath); err == nil && json.Unmarshal(data, &prefs) == nil {
		d.autoEdit.Store(prefs.AutoOpenEditor)
	}
}

// Preferences 返回剪辑偏好和系统视频目录下的实际保存位置。
func (d *Desktop) Preferences() PreferenceView {
	// 路径只用于展示，打开目录仍由宿主决定。
	return PreferenceView{
		AutoOpenEditor: d.autoEdit.Load(),
		Directory:      d.videos,
	}
}

type PreferenceView struct {
	AutoOpenEditor bool   `json:"autoOpenEditor"`
	Directory      string `json:"directory"`
}

// SetAutoOpenEditor 在写入成功后才更改本次进程的自动剪辑行为。
func (d *Desktop) SetAutoOpenEditor(enabled bool) error {
	// 与退出串行，确保下次启动读取到用户最后保存的值。
	d.gate.Lock()
	defer d.gate.Unlock()
	if err := os.MkdirAll(filepath.Dir(d.settingsPath), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(Preferences{AutoOpenEditor: enabled}, "", "    ")
	if err != nil {
		return err
	}

	// 先在同一目录写完再替换，避免写入中断导致旧的偏好丢失。
	tmp := d.settingsPath + ".tmp"
	defer os.Remove(tmp)
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, d.settingsPath); err != nil {
		return err
	}
	d.autoEdit.Store(enabled)
	return nil
}

// OpenDirectory 从偏好设置打开原片目录，首次使用时创建。
func (d *Desktop) OpenDirectory() error {
	// 不接受前端传入任意路径。
	if err := os.MkdirAll(d.videos, 0o700); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(d.videos)
}

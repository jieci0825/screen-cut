package host

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"screen-cut/internal/recording"
)

// Preferences 保存录制默认值和完成后的动作，不包含预配置面板的临时修改。
type Preferences struct {
	AutoOpenEditor bool               `json:"autoOpenEditor"`
	Recording      recording.Settings `json:"recording"`
}

// loadPreferences 在窗口创建前补齐旧版本未保存的录制偏好。
func (d *Desktop) loadPreferences() {
	// 文件不可用时默认静默保存，单个字段异常时保留其他可读设置。
	if data, err := os.ReadFile(d.settingsPath); err == nil {
		_ = json.Unmarshal(data, &d.prefs)
	}
	d.prefs.Recording = d.prefs.Recording.Normalized()
}

// Preferences 返回已保存的偏好副本和原片目录。
func (d *Desktop) Preferences() PreferenceView {
	// 等待写入完成，避免刚打开的预配置面板读到一半的修改。
	d.gate.Lock()
	defer d.gate.Unlock()
	return PreferenceView{
		AutoOpenEditor: d.prefs.AutoOpenEditor,
		Recording:      d.prefs.Recording,
		Directory:      d.videos,
	}
}

type PreferenceView struct {
	AutoOpenEditor bool               `json:"autoOpenEditor"`
	Recording      recording.Settings `json:"recording"`
	Directory      string             `json:"directory"`
}

// SetAutoOpenEditor 在写入成功后才更改本次进程的自动剪辑行为。
func (d *Desktop) SetAutoOpenEditor(enabled bool) error {
	// 仅更新完成后的动作，保留最近保存的录制参数。
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.AutoOpenEditor = enabled
	return d.savePreferences(next)
}

// SetRecordingDefaults 只从偏好设置保存下次打开面板时使用的录制参数。
func (d *Desktop) SetRecordingDefaults(settings recording.Settings) error {
	// 非法值应由界面提示用户修改，不能静默改成其他档位。
	if settings != settings.Normalized() {
		return errors.New("录制参数无效，请检查时长、帧率和画质")
	}
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.Recording = settings
	return d.savePreferences(next)
}

// savePreferences 在持有 gate 时写入完整快照，失败时继续使用旧偏好。
func (d *Desktop) savePreferences(next Preferences) error {
	// 先把用户目录和本次完整配置准备好。
	if err := os.MkdirAll(filepath.Dir(d.settingsPath), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(next, "", "    ")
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
	d.prefs = next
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

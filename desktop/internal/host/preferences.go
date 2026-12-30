package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"screen-cut/internal/project"
	"screen-cut/internal/recording"
)

// CompletionAction 指定原片保存成功后执行的操作。
type CompletionAction string

const (
	saveOnly        CompletionAction = "saveOnly"
	openEditor      CompletionAction = "openEditor"
	revealInFolder  CompletionAction = "revealInFolder"
	copyToClipboard CompletionAction = "copyToClipboard"
)

// valid 判断配置文件或设置窗口指定的操作是否受支持。
func (action CompletionAction) valid() bool {
	// 读取和写入共用同一组选项。
	return action == saveOnly || action == openEditor || action == revealInFolder || action == copyToClipboard
}

// RecordingDefaults 在单次录制参数之外保存面板的默认方式和选区偏好。
type RecordingDefaults struct {
	recording.Settings
	DefaultMode    string `json:"defaultMode"`
	RememberRegion bool   `json:"rememberRegion"`
}

// normalized 为旧配置补齐录制方式，并沿用单次录制的参数校验。
func (s RecordingDefaults) normalized() RecordingDefaults {
	// 「沿用上次」只用于预选，开始录制仍需指定具体方式。
	switch s.DefaultMode {
	case "display", "region", "window", "last":
	default:
		s.DefaultMode = "display"
	}
	s.Settings = s.Settings.Normalized()
	return s
}

// Preferences 保存录制默认值、输入效果、快捷键、提示音、保存位置和完成后的动作。
type Preferences struct {
	Shortcuts        Shortcuts              `json:"shortcuts"`
	PlaySound        bool                   `json:"playSound"`
	CompletionAction CompletionAction       `json:"completionAction"`
	Recording        RecordingDefaults      `json:"recording"`
	Effects          recording.InputEffects `json:"effects"`
	Directory        string                 `json:"directory"`
	Files            project.FileSettings   `json:"files"`
}

// preferencesFile 将录制历史保留在宿主，避免把显示器系统标识传给页面。
type preferencesFile struct {
	Preferences
	LastMode   string      `json:"lastMode,omitempty"`
	LastRegion savedRegion `json:"lastRegion,omitzero"`
}

type savedRegion struct {
	DisplayID int64            `json:"displayId"`
	Region    recording.Region `json:"region"`
}

// loadPreferences 读取用户偏好并兼容旧版自动剪辑开关。
func (d *Desktop) loadPreferences() {
	var saved struct {
		preferencesFile
		AutoOpenEditor bool `json:"autoOpenEditor"`
	}
	// 缺失的字段使用初始值，显式关闭的提醒和留空的文件名前缀需要保留。
	saved.PlaySound = true
	saved.Files = project.DefaultFileSettings()
	if data, err := os.ReadFile(d.settingsPath); err == nil {
		_ = json.Unmarshal(data, &saved)
	}
	d.prefs = saved.preferencesFile

	// 旧配置只在缺少新选项时生效，下次保存只写入新的操作。
	if d.prefs.CompletionAction == "" && saved.AutoOpenEditor {
		d.prefs.CompletionAction = openEditor
	}
	if !d.prefs.CompletionAction.valid() {
		d.prefs.CompletionAction = revealInFolder
	}

	// 只使用绝对路径，已选择的目录暂时不可用时保留设置并报告写入错误。
	if !filepath.IsAbs(d.prefs.Directory) {
		d.prefs.Directory = d.defaultDirectory
	}
	d.prefs.Recording = d.prefs.Recording.normalized()
	d.prefs.Effects = d.prefs.Effects.Normalized()
	d.prefs.Files = d.prefs.Files.Normalized()
	if !d.prefs.Recording.RememberRegion {
		d.prefs.LastRegion = savedRegion{}
	}
}

type PreferenceView struct {
	Preferences
	InitialMode       string    `json:"initialMode"`
	CanResetDirectory bool      `json:"canResetDirectory"`
	ShortcutIssues    Shortcuts `json:"shortcutIssues"`
}

// Preferences 返回已保存的偏好、目录状态和当前无法启用的快捷键。
func (d *Desktop) Preferences() PreferenceView {
	// 等待写入完成，避免刚打开的预配置面板读到一半的修改。
	d.gate.Lock()
	defer d.gate.Unlock()

	// 预选时解析「沿用上次」，首次使用或历史记录无效时默认全屏。
	mode := d.prefs.Recording.DefaultMode
	if mode == "last" {
		mode = d.prefs.LastMode
		if mode != "region" && mode != "window" {
			mode = "display"
		}
	}
	return PreferenceView{
		Preferences:       d.prefs.Preferences,
		InitialMode:       mode,
		CanResetDirectory: d.prefs.Directory != d.defaultDirectory,
		ShortcutIssues:    d.shortcutIssues,
	}
}

// chooseDirectory 由系统选择目录，取消时返回空路径。
func chooseDirectory(ctx context.Context, title, directory string) (string, error) {
	// 录屏偏好和单次导出都从当前保存位置开始选择。
	dirs, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent:            mygo.CallerWindow(ctx),
		Title:             title,
		ButtonLabel:       "保存到此处",
		DefaultPath:       directory,
		Directory:         true,
		CreateDirectories: true,
	})
	if err != nil || len(dirs) == 0 {
		return "", err
	}
	return dirs[0], ctx.Err()
}

// ChangeSaveDirectory 使用系统选择的目录或恢复默认位置，从下一次录制生效。
func (d *Desktop) ChangeSaveDirectory(ctx context.Context, reset bool) error {
	// 选择期间不占用录制锁，取消选择保留原设置。
	directory := d.defaultDirectory
	if !reset {
		selected, err := chooseDirectory(ctx, "选择录屏保存位置", d.Preferences().Directory)
		if err != nil || selected == "" {
			return err
		}
		directory = selected
	}

	// 确认可创建和清理文件，避免到录制时才发现目录不可写。
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("无法创建录屏目录：%w", err)
	}
	probe, err := os.CreateTemp(directory, ".screen-cut-*")
	if err != nil {
		return fmt.Errorf("无法写入录屏目录：%w", err)
	}
	if err := errors.Join(probe.Close(), os.Remove(probe.Name())); err != nil {
		return fmt.Errorf("无法清理录屏目录中的临时文件：%w", err)
	}

	// 只合并新路径，保留选择期间更新的其他偏好。
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.Directory = directory
	return d.savePreferences(next)
}

// SetFileSettings 保存文件管理偏好，根目录只能通过系统选择器修改。
func (d *Desktop) SetFileSettings(files project.FileSettings) error {
	// 设置页面提交的非法名称直接报错，保留之前的有效配置。
	normalized := files.Normalized()
	if files.Prefix != normalized.Prefix {
		return errors.New(`文件名前缀不能以点开头，也不能包含控制字符或 <>:"/\|?*，请使用简短的有效名称`)
	}
	if files != normalized {
		return errors.New("日期或时间格式无效，请重新选择")
	}

	// 只合并文件规则，保留录制期间更新的其他偏好。
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.Files = files
	return d.savePreferences(next)
}

// SetInputEffects 保存下次录制使用的鼠标和按键显示偏好。
func (d *Desktop) SetInputEffects(effects recording.InputEffects) error {
	// 仅加载旧配置时允许回退，设置窗口必须提交受支持的档位。
	if effects != effects.Normalized() {
		return errors.New("鼠标与按键设置无效，请重新选择")
	}
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.Effects = effects
	return d.savePreferences(next)
}

// SetPlaySound 保存开始和停止录制时的提示音开关。
func (d *Desktop) SetPlaySound(enabled bool) error {
	// 只更新提示音，不改变录制时选择的音源。
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.PlaySound = enabled
	return d.savePreferences(next)
}

// SetCompletionAction 保存录制成功后要执行的操作。
func (d *Desktop) SetCompletionAction(action CompletionAction) error {
	// 拒绝无效操作，避免覆盖用户之前的选择。
	if !action.valid() {
		return errors.New("录制完成后的操作无效")
	}

	// 仅更新完成后的动作，保留最近保存的录制参数。
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.CompletionAction = action
	return d.savePreferences(next)
}

// SetRecordingDefaults 只从偏好设置保存下次打开面板时使用的录制参数。
func (d *Desktop) SetRecordingDefaults(settings RecordingDefaults) error {
	// 非法值应由界面提示用户修改，不能静默改成其他档位。
	if settings != settings.normalized() {
		return errors.New("录制参数无效，请检查录制方式、时长、帧率和画质")
	}
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.Recording = settings
	// 关闭时一并清除坐标，再开启时从下一次选区录制开始记忆。
	if !settings.RememberRegion {
		next.LastRegion = savedRegion{}
	}
	return d.savePreferences(next)
}

// rememberRecording 在首帧写入后记录本次方式，其他录制方式保留上次选区。
func (d *Desktop) rememberRecording(options recording.StartOptions) error {
	// 显示器标识取自宿主，本次枚举的临时来源 ID 不能跨面板使用。
	d.gate.Lock()
	defer d.gate.Unlock()
	next := d.prefs
	next.LastMode = options.Mode
	if options.Mode == "region" && next.Recording.RememberRegion {
		next.LastRegion = savedRegion{
			DisplayID: d.display.ID,
			Region:    options.Region,
		}
	}

	// 重复使用同一方式和范围时跳过磁盘写入。
	if next.LastMode == d.prefs.LastMode && next.LastRegion == d.prefs.LastRegion {
		return nil
	}
	return d.savePreferences(next)
}

// savePreferences 在持有 gate 时写入完整快照，失败时继续使用旧偏好。
func (d *Desktop) savePreferences(next preferencesFile) error {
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

// OpenDirectory 从偏好设置打开当前录屏目录，首次使用时创建。
func (d *Desktop) OpenDirectory() error {
	// 使用同一份目录快照完成创建和打开。
	directory := d.Preferences().Directory
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	return mygo.Shell.OpenPath(directory)
}

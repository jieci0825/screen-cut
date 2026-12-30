// Package project 管理录屏的临时路径、原片和工程元数据。
package project

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Store struct {
	Projects string
}

// Original 只在媒体可读且文件已经提交后对外提供。
type Original struct {
	ID         string `json:"projectId"`
	SessionID  string `json:"sessionId"`
	Path       string `json:"path"`
	DurationUs int64  `json:"durationUs"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	FrameRate  int    `json:"frameRate"`
	Resolution string `json:"resolution"`
	HasAudio   bool   `json:"hasAudio"`
	Bytes      int64  `json:"bytes"`
	Modified   string `json:"modified"`
	identity   os.FileInfo
}

// Media 是由系统重新读出的媒体信息。
type Media struct {
	DurationUs int64
	Width      int
	Height     int
	HasAudio   bool
}

// Pending 同时记录两个路径，文件移动后仍可按原记录找到原片。
type Pending struct {
	Version   int       `json:"version"`
	SessionID string    `json:"sessionId"`
	ProjectID string    `json:"projectId"`
	Temp      string    `json:"temp,omitempty"`
	Target    string    `json:"target"`
	Original  *Original `json:"original,omitempty"`
	manifest  string
}

// Reserve 在首次写入前为这次录制单独建立工程。
func (s Store) Reserve(sessionID, root string, files FileSettings, started time.Time) (*Pending, error) {
	// 目录和文件名使用同一个开始时间，跨午夜录制也归入开始当天。
	directory := files.Directory(root, started)
	for _, dir := range []string{directory, s.Projects} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	}
	id := rand.Text()
	dir := filepath.Join(s.Projects, id)
	if err := os.Mkdir(dir, 0o700); err != nil {
		return nil, err
	}

	// 临时文件使用独立随机名，与原片放在同一目录以便原子提交。
	p := &Pending{
		Version:   1,
		SessionID: sessionID,
		ProjectID: id,
		Temp:      filepath.Join(directory, "."+id+".recording.mp4"),
		Target:    filepath.Join(directory, files.filename(started)),
		manifest:  filepath.Join(dir, "project.json"),
	}
	if err := p.save(); err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	return p, nil
}

// save 写入完整 JSON 后再替换工程记录。
func (p *Pending) save() error {
	// 同目录替换，写入失败时保留上一次完整记录。
	tmp := p.manifest + ".tmp"
	defer os.Remove(tmp)
	data, err := json.MarshalIndent(p, "", "    ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.manifest)
}

// Commit 先以独占方式发布视频，再记录实际尺寸和本次录制选择的档位。
func (p *Pending) Commit(media Media, frameRate int, resolution string) (*Original, error) {
	// 只提交包含有效视频轨的普通文件。
	file, err := os.Open(p.Temp)
	if err != nil {
		return nil, err
	}
	// Windows 的路径查询可能延迟读取文件 ID，必须在改名前从句柄取得。
	info, err := file.Stat()
	file.Close()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || media.DurationUs <= 0 || media.Width <= 0 || media.Height <= 0 {
		return nil, errors.New("录屏没有可读取的视频轨")
	}
	// 由独占改名判断重名，避免检查之后有其他程序抢先创建同名文件。
	base := strings.TrimSuffix(p.Target, ".mp4")
	for n := 2; ; n++ {
		err := Publish(p.Temp, p.Target)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		// 移动前先记录新的候选路径，意外退出后仍能找到原片。
		p.Target = fmt.Sprintf("%s (%d).mp4", base, n)
		if err := p.save(); err != nil {
			return nil, err
		}
	}

	// 发布后即使工程更新失败也不回滚原片，保留原来的路径记录。
	p.Temp = ""
	p.Original = &Original{
		ID:         p.ProjectID,
		SessionID:  p.SessionID,
		Path:       p.Target,
		DurationUs: media.DurationUs,
		Width:      media.Width,
		Height:     media.Height,
		FrameRate:  frameRate,
		Resolution: resolution,
		HasAudio:   media.HasAudio,
		Bytes:      info.Size(),
		Modified:   info.ModTime().UTC().Format(time.RFC3339Nano),
		identity:   info,
	}
	if err := p.save(); err != nil {
		return nil, fmt.Errorf("原片已保存至 %s，工程写入失败：%w", p.Target, err)
	}
	return p.Original, nil
}

// Abort 仅清理本次未写入内容的工程，保留非空残片的位置。
func (p *Pending) Abort(cause error) error {
	// 文件已经发布时保留原片和未完成记录。
	if p.Temp == "" {
		return cause
	}
	info, err := os.Lstat(p.Temp)
	if err == nil && info.Mode().IsRegular() && info.Size() == 0 {
		err = os.Remove(p.Temp)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w。请保留临时文件 %s", cause, p.Temp)
	}

	// 只删除分配给本会话的已知文件，不递归删除目录。
	if err == nil || errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(p.manifest)
		_ = os.Remove(filepath.Dir(p.manifest))
	}
	return cause
}

// Open 只读打开已提交原片，拒绝同名替换或外部修改过的视频。
func (o *Original) Open() (*os.File, error) {
	// 核对实际打开的文件，避免路径检查与读取使用不同对象。
	file, err := os.Open(o.Path)
	if err != nil {
		return nil, fmt.Errorf("无法打开原片：%w", err)
	}
	info, err := file.Stat()
	if err != nil || !os.SameFile(o.identity, info) || info.Size() != o.Bytes || !info.ModTime().Equal(o.identity.ModTime()) {
		file.Close()
		return nil, errors.New("原片已被替换或修改，请检查文件")
	}
	return file, nil
}

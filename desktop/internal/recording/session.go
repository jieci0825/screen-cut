// Package recording 串行处理来自界面、原生采集和应用退出的录制命令。
package recording

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"time"

	"screen-cut/internal/project"
)

// Engine 只向当前会话的临时文件写入，返回后由宿主提交。
type Engine interface {
	Start(sessionID, path string, options StartOptions) error
	SetPaused(sessionID string, paused bool) (Stats, error)
	Stop(sessionID string) (Stats, error)
	Inspect(path string) (project.Media, error)
}

// Region 是相对于目标显示器的矩形，只有选区录制才会使用。
type Region struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// StartOptions 固定本次录制的来源、范围、输入和视频设置。
type StartOptions struct {
	Mode        string   `json:"mode"`
	SourceID    string   `json:"sourceId"`
	Region      Region   `json:"region"`
	HideCursor  bool     `json:"hideCursor"`
	ShowKeys    bool     `json:"showKeys"`
	SystemAudio bool     `json:"systemAudio"`
	Microphone  bool     `json:"microphone"`
	Settings    Settings `json:"settings"`
	// 宿主在开录前固定效果和文件规则，页面提交的临时参数不能覆盖它们。
	Effects InputEffects         `json:"-"`
	Files   project.FileSettings `json:"-"`
}

type Stats struct {
	ElapsedUs int64
	Frames    int
	Dropped   int
	MaxGapUs  int64
}

const (
	Idle      = "idle"
	Starting  = "starting"
	Recording = "recording"
	Pausing   = "pausing"
	Paused    = "paused"
	Resuming  = "resuming"
	Finishing = "finishing"
)

// Snapshot 始终将当前进度和最后一份可读原片分开。
type Snapshot struct {
	Sequence  int64             `json:"sequence"`
	State     string            `json:"state"`
	SessionID string            `json:"sessionId"`
	Source    string            `json:"source"`
	Options   StartOptions      `json:"options"`
	StartupUs int64             `json:"startupUs"`
	ElapsedUs int64             `json:"elapsedUs"`
	Bytes     int64             `json:"bytes"`
	LowSpace  bool              `json:"-"`
	Frames    int               `json:"frames"`
	Dropped   int               `json:"dropped"`
	MaxGapUs  int64             `json:"maxGapUs"`
	Warning   string            `json:"warning"`
	ErrorCode string            `json:"errorCode"`
	Message   string            `json:"message"`
	Original  *project.Original `json:"original"`
}

type session struct {
	id      string
	started time.Time
	timer   *time.Timer
	pause   chan bool
	stop    chan struct{}
	done    chan struct{}
	err     error
}

type Controller struct {
	engine  Engine
	store   project.Store
	emit    func(Snapshot)
	queue   chan func()
	current *session
	view    Snapshot
}

// New 每个宿主只启动一个会话循环，系统调用由独立的录制任务执行。
func New(engine Engine, store project.Store, emit func(Snapshot)) *Controller {
	// 首次读取也携带有效序号，页面重载时仍使用同一序列。
	c := &Controller{
		engine: engine,
		store:  store,
		emit:   emit,
		queue:  make(chan func(), 32),
		view: Snapshot{
			Sequence: 1,
			State:    Idle,
		},
	}
	go func() {
		for command := range c.queue {
			command()
		}
	}()
	return c
}

// publish 在串行循环内发布一份独立快照。
func (c *Controller) publish() {
	// 旧请求的响应和新事件可能在页面中乱序到达。
	c.view.Sequence++
	c.emit(c.view)
}

// Snapshot 返回先前所有命令生效后的状态。
func (c *Controller) Snapshot() Snapshot {
	// 只传出值和不可变的原片引用。
	result := make(chan Snapshot, 1)
	c.queue <- func() { result <- c.view }
	return <-result
}

// Start 在发起系统调用之前占用录制会话并固定保存目录。
func (c *Controller) Start(options StartOptions, name, directory string) (Snapshot, error) {
	// 来源引用必须来自宿主刚刚读取的列表。
	if options.SourceID == "" || name == "" {
		return Snapshot{}, errors.New("请刷新并选择录制目标")
	}
	result := make(chan Snapshot, 1)
	c.queue <- func() {
		if c.view.State != Idle {
			result <- Snapshot{}
			return
		}

		// 启动失败也保留上一份已提交的原片。
		s := &session{
			id:      rand.Text(),
			started: time.Now(),
			pause:   make(chan bool, 1),
			stop:    make(chan struct{}),
			done:    make(chan struct{}),
		}
		c.current = s
		c.view = Snapshot{
			Sequence:  c.view.Sequence,
			State:     Starting,
			SessionID: s.id,
			Source:    name,
			Options:   options,
			Original:  c.view.Original,
		}
		c.publish()
		result <- c.view
		go c.record(s, options, directory)
	}
	view := <-result
	if view.SessionID == "" {
		return Snapshot{}, errors.New("上一次录制尚未结束")
	}
	return view, nil
}

// Update 接受原生端的首帧、进度和来源中断通知。
func (c *Controller) Update(id string, stats Stats, interruption, warning string) {
	// 启动成功以第一帧写入为准，已进入收尾时只允许补充警告。
	c.queue <- func() {
		if c.current == nil || c.current.id != id || c.view.State == Idle {
			return
		}
		if c.view.State != Finishing && c.view.State != Paused && stats.Frames > 0 {
			if c.view.State == Starting {
				c.view.StartupUs = time.Since(c.current.started).Microseconds()
				c.view.State = Recording
			}
			c.applyStats(stats)
			c.scheduleStop()
		}
		if interruption != "" {
			c.view.Warning = interruption
			c.requestStop()
		} else if warning != "" && c.view.Warning == "" {
			// 音源中断时保留其他音源和画面，警告随原片显示。
			c.view.Warning = warning
		}
		c.publish()
	}
}

// applyStats 采用单调采集时钟，忽略延迟送达的旧进度。
func (c *Controller) applyStats(stats Stats) {
	// 封装后的实际时长将由媒体信息最终校准。
	if stats.Frames >= c.view.Frames {
		c.view.ElapsedUs = max(stats.ElapsedUs, c.view.ElapsedUs)
		c.view.Frames = stats.Frames
		c.view.Dropped = stats.Dropped
		c.view.MaxGapUs = stats.MaxGapUs
	}
}

// scheduleStop 从首帧或恢复后的媒体进度开始计时，画面静止时也能按时停止。
func (c *Controller) scheduleStop() {
	// 原生进度也能发现已经到时的录制，包括暂停确认恰好越过终点的情况。
	seconds := c.view.Options.Settings.DurationSeconds
	if seconds == 0 {
		return
	}
	remaining := time.Duration(seconds)*time.Second - time.Duration(c.view.ElapsedUs)*time.Microsecond
	if remaining <= 0 {
		c.requestStop()
		return
	}

	// 已在计时时不跟随每次上报重置，防止回调延迟逐次累加。
	s := c.current
	if c.view.State != Recording || s.timer != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(remaining, func() {
		c.queue <- func() {
			// 暂停前的回调可能晚于继续命令，必须同时匹配会话和计时器。
			if c.current != s || s.timer != timer || c.view.State != Recording {
				return
			}
			// 到点时托盘显示完整目标时长，封装后仍以视频轨的实际时长为准。
			c.view.ElapsedUs = int64(seconds) * 1_000_000
			c.requestStop()
			c.publish()
		}
	})
	s.timer = timer
}

// clearTimer 在会话队列里使已投递的定时回调失效。
func (s *session) clearTimer() {
	// 暂停和停止共用这一条取消路径。
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// SetPaused 只接受当前会话从录制到暂停或从暂停到录制的单次切换。
func (c *Controller) SetPaused(id string, paused bool) {
	// 菜单带上点击时的目标状态，重复点击不能撤销刚完成的操作。
	c.queue <- func() {
		if c.current == nil || c.current.id != id {
			return
		}
		switch {
		case paused && c.view.State == Recording:
			c.current.clearTimer()
			c.view.State = Pausing
		case !paused && c.view.State == Paused:
			c.view.State = Resuming
		default:
			return
		}
		c.current.pause <- paused
		c.publish()
	}
}

// CanStop 允许启动、录制、暂停和切换期间使用同一条收尾路径。
func (view Snapshot) CanStop() bool {
	// 空闲和正在收尾的会话都无需再向写入器发命令。
	return view.State != Idle && view.State != Finishing
}

// requestStop 保证每个会话只发送一次结束信号。
func (c *Controller) requestStop() {
	// 启动过程尚未返回时，录制任务会在启动后立即收尾。
	if c.view.CanStop() {
		c.current.clearTimer()
		c.view.State = Finishing
		close(c.current.stop)
	}
}

// Stop 让同一会话的所有调用者等待同一次写入和原片提交。
func (c *Controller) Stop(id string) error {
	// 等待文件封装时让出串行循环，仍能接收系统中断。
	wait := make(chan *session, 1)
	c.queue <- func() {
		if c.current == nil || c.current.id != id {
			wait <- nil
			return
		}
		if c.view.CanStop() {
			c.requestStop()
			c.publish()
		}
		wait <- c.current
	}
	s := <-wait
	if s == nil {
		return errors.New("录制会话已失效")
	}
	<-s.done
	return s.err
}

// record 按分配、启动、排空、检查和提交的顺序管理一次原生录制。
func (c *Controller) record(s *session, options StartOptions, directory string) {
	// 每条退出路径都由同一个命令释放会话，失败时只清理空文件。
	var stats Stats
	var original *project.Original
	code := "storage"
	pending, err := c.store.Reserve(s.id, directory, options.Files, s.started)
	defer func() {
		if err != nil && pending != nil {
			err = pending.Abort(err)
		}
		c.queue <- func() {
			s.clearTimer()
			c.applyStats(stats)
			c.view.State = Idle
			c.view.LowSpace = false
			if err != nil {
				c.view.ErrorCode = code
				c.view.Message = err.Error()
			} else if original != nil {
				c.view.Original = original
				c.view.ElapsedUs = original.DurationUs
				c.view.Bytes = original.Bytes
			}
			s.err = err
			c.publish()
			close(s.done)
		}
	}()
	if err != nil {
		return
	}

	// 预留路径期间已经取消时无需打开系统采集。
	select {
	case <-s.stop:
		pending.Abort(nil)
		return
	default:
	}
	code = "start"
	if err = c.engine.Start(s.id, pending.Temp, options); err != nil {
		return
	}

	// 容量查询可能等待外接盘响应，独立检查以免延迟暂停和停止。
	if options.Files.WarnLowSpace {
		go c.watchSpace(s, filepath.Dir(pending.Temp))
	}

	// 收尾始终在负责启动的任务中执行，不与原生初始化并发。
	c.waitForStop(s, pending.Temp)
	code = "finish"
	stats, err = c.engine.Stop(s.id)
	if err != nil {
		return
	}
	code = "invalid_media"
	media, err := c.engine.Inspect(pending.Temp)
	if err != nil {
		return
	}
	// 开启声音后如果封装丢失音轨，保留临时文件并明确提示。
	if (options.SystemAudio || options.Microphone) && !media.HasAudio {
		err = errors.New("录屏缺少预期的音轨，请检查录音设备和权限")
		return
	}
	code = "commit"
	original, err = pending.Commit(media, options.Settings.FrameRate, options.Settings.Resolution)
}

// watchSpace 只更新本次录制的托盘提醒，不影响录制状态和原片警告。
func (c *Controller) watchSpace(s *session, directory string) {
	// 用户确认低空间后继续录制时立即标注，此后每十秒复查一次。
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		if available, err := project.AvailableBytes(directory); err == nil {
			low := available < project.LowSpaceBytes
			c.queue <- func() {
				// 丢弃已停止或过期的结果，空间恢复时同步清除提醒。
				if c.current == s && c.view.CanStop() && c.view.LowSpace != low {
					c.view.LowSpace = low
					c.publish()
				}
			}
		}
		select {
		case <-s.stop:
			return
		case <-ticker.C:
		}
	}
}

// waitForStop 串行执行原生切换和停止命令，定期读取文件大小并检查首帧超时。
func (c *Controller) waitForStop(s *session, path string) {
	// 不在原生帧回调、界面线程或状态循环中访问文件。
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case paused := <-s.pause:
			// 停止优先于尚未送达写入器的切换，尤其不能在退出时恢复录制。
			select {
			case <-s.stop:
				return
			default:
			}
			stats, err := c.engine.SetPaused(s.id, paused)
			c.queue <- func() {
				if c.current != s || !c.view.CanStop() {
					return
				}
				// 无法确认写入器状态时保留已有内容，避免用户以为已暂停却仍在录制。
				if err != nil {
					c.view.Warning = "无法切换录制状态，录制已停止。" + err.Error()
					c.requestStop()
				} else {
					c.applyStats(stats)
					c.view.State = Recording
					if paused {
						c.view.State = Paused
					}
					c.scheduleStop()
				}
				c.publish()
			}
		case <-ticker.C:
			info, err := os.Stat(path)
			c.queue <- func() {
				if c.current != s || c.view.State == Finishing {
					return
				}
				if err == nil {
					c.view.Bytes = info.Size()
				}
				if c.view.State == Starting && time.Since(s.started) >= 10*time.Second {
					c.view.Warning = "等待首帧超时，请检查录制目标是否可用"
					c.requestStop()
				}
				c.publish()
			}
		}
	}
}

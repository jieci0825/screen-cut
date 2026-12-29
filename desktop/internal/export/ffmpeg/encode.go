// Package ffmpeg 只根据输出清单构造本地编码进程。
package ffmpeg

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"screen-cut/internal/timeline"
)

const frameRate = 30

// Encode 从片头解码以包含覆盖选区起点的静止帧，按目标帧率重建显示区间。
func Encode(ctx context.Context, binary, input, output string, plan timeline.OutputPlan, bitrate int, hasAudio bool, progress func(int)) error {
	// 当前只导出一段，拒绝静默忽略其他片段。
	if len(plan.Segments) != 1 || plan.DurationUs <= 0 {
		return errors.New("需要一个有效的连续片段")
	}
	// 先把选区起点平移到零，fps 会保留覆盖零点的最后一帧。
	start := plan.Segments[0].StartUs
	frames := max(int64(1), (plan.DurationUs*frameRate+500_000)/1_000_000)
	filter := fmt.Sprintf(
		"settb=AVTB,setpts=PTS-STARTPTS-%d,fps=%d:start_time=0:round=up,tpad=stop_mode=clone:stop_duration=0.1,trim=end_frame=%d,setpts=PTS-STARTPTS",
		start, frameRate, frames,
	)

	// 明确选择视频轨、平台编码器和输出容器，不经命令行解释器。
	args := []string{
		"-nostdin", "-hide_banner", "-loglevel", "error", "-xerror", "-n",
		"-progress", "pipe:1", "-nostats", "-i", input,
		"-map", "0:v:0", "-vf", filter,
	}
	// 音画共用原片选区，音频保留采样精度，不按视频帧率取整。
	if hasAudio {
		audio := fmt.Sprintf("atrim=start=%dus:end=%dus,asetpts=PTS-STARTPTS", start, plan.Segments[0].EndUs)
		args = append(args, "-map", "0:a:0", "-af", audio, "-c:a", "aac", "-b:a", "160k")
	}
	if runtime.GOOS == "windows" {
		args = append(args, "-c:v", "h264_mf", "-pix_fmt", "nv12")
	} else {
		args = append(args, "-c:v", "h264_videotoolbox", "-allow_sw", "1", "-pix_fmt", "yuv420p")
	}
	args = append(args, "-b:v", strconv.Itoa(bitrate), "-movflags", "+faststart", "-f", "mp4", output)
	cmd := exec.CommandContext(ctx, binary, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("无法启动应用内的 FFmpeg：%w", err)
	}

	// 以实际编码的媒体时间报告进度，文件检查和提交完成前最多显示 99%。
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		if value, ok := strings.CutPrefix(lines.Text(), "out_time_us="); ok {
			if us, err := strconv.ParseInt(value, 10, 64); err == nil && us > 0 {
				progress(int(min(99, us*100/plan.DurationUs)))
			}
		}
	}
	if lines.Err() != nil {
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("视频编码失败：%w %s", err, strings.TrimSpace(stderr.String()))
	}
	return lines.Err()
}

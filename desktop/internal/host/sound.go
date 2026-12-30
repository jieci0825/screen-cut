package host

import (
	"math"

	"github.com/egoist/mygo/audio"
)

// 开始用上行音，结束用下行音。两段声音只生成一次，播放时才打开输出设备。
var (
	recordingStartSound = recordingChime(659, 1047)
	recordingStopSound  = recordingChime(784, 523)
)

// recordingChime 合成两个起音清晰、尾音交叠的短铃声。
func recordingChime(firstHz, secondHz float64) *audio.Sound {
	// 两个音相隔 140 毫秒起奏，整段提示音持续 440 毫秒。
	const (
		sampleRate    = 48000
		attackSamples = sampleRate * 5 / 1000
		stepSamples   = sampleRate * 140 / 1000
		noteSamples   = sampleRate * 300 / 1000
	)
	samples := make([]float32, stepSamples+noteSamples)

	// 短暂淡入防止爆音，加入比基音衰减更快的二次谐波，让起音更明亮。
	for note, hz := range []float64{firstHz, secondHz} {
		for i := range noteSamples {
			attack := min(1, float64(i)/attackSamples)
			tail := 1 - float64(i)/(noteSamples-1)
			phase := 2 * math.Pi * hz * float64(i) / sampleRate
			wave := math.Sin(phase) + 0.22*tail*math.Sin(2*phase)
			samples[note*stepSamples+i] += float32(0.36 * attack * tail * tail * wave)
		}
	}
	return audio.NewSound(sampleRate, 1, samples)
}

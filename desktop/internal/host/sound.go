package host

import (
	"math"

	"github.com/egoist/mygo/audio"
)

// 开始用上行音，结束用下行音。两段声音只生成一次，播放时才打开输出设备。
var (
	recordingStartSound = recordingChime(660, 880)
	recordingStopSound  = recordingChime(880, 660)
)

// recordingChime 合成两个各 100 毫秒的短音。
func recordingChime(firstHz, secondHz float64) *audio.Sound {
	// 每个音符的两端平滑过渡到静音，避免切换频率时出现爆音。
	const sampleRate = 48000
	const noteSamples = sampleRate / 10
	samples := make([]float32, 2*noteSamples)
	for note, hz := range []float64{firstHz, secondHz} {
		for i := range noteSamples {
			fade := math.Sin(math.Pi * float64(i) / noteSamples)
			wave := math.Sin(2 * math.Pi * hz * float64(i) / sampleRate)
			samples[note*noteSamples+i] = float32(0.18 * fade * fade * wave)
		}
	}
	return audio.NewSound(sampleRate, 1, samples)
}

import { onMounted, onUnmounted, ref, useTemplateRef } from 'vue'

import { desktopApi } from '../bridge'
import { errorMessage } from '../format'

import type { ClipRange, Original } from '../bridge'

/** 控制原片定位与单段播放，播放头位置来自媒体元素。 */
export function usePlayer(original: Original) {
    const video = useTemplateRef<HTMLVideoElement>('video')
    const url = ref('')
    const issue = ref('')
    const ready = ref(false)
    const playing = ref(false)
    const playheadUs = ref(0)
    let frame = 0
    let range: ClipRange | undefined
    let scrubbing = false
    let generation = 0

    /** 停止预览，并使在途的选区校验请求失效。 */
    function pause() {
        // 用户操作后不允许旧请求自动开始播放。
        generation++
        range = undefined
        scrubbing = false
        cancelAnimationFrame(frame)
        video.value?.pause()
        playing.value = false
    }

    /** 用浏览器解码时钟更新播放头，选段播完即暂停。 */
    function sync() {
        // 静止画面也可能跨过切点，不依赖收到新的视频帧。
        const player = video.value
        if (!player || scrubbing || player.seeking) return
        const position = Math.round(player.currentTime * 1_000_000)
        if (range && position >= range.endUs) {
            seek(range.endUs)
            return
        }
        playheadUs.value = Math.min(original.durationUs, position)

        // 拖过片尾又移回时，迟到的 ended 事件不能中断刚恢复的播放。
        if (player.ended && playing.value) pause()
    }

    /** 播放期间持续检查终点，后台窗口另由 timeupdate 同步。 */
    function tick() {
        // 暂停和组件卸载时停止帧回调。
        sync()
        if (playing.value) frame = requestAnimationFrame(tick)
    }

    /** 让播放头和原片画面一起定位到目标时间。 */
    function setPosition(us: number) {
        // 拖动期间立即更新滑块，等待 seeked 后再用真实时间校准。
        playheadUs.value = us
        if (video.value && ready.value) video.value.currentTime = us / 1_000_000
    }

    /** 调整剪切点或播到选段终点后，停在对应画面。 */
    function seek(us: number) {
        // 调整剪切点后保持暂停，方便核对这一帧。
        pause()
        setPosition(us)
    }

    /** 拖动时只暂停媒体，保留拖动前的播放意图和选段范围。 */
    function scrub(us?: number) {
        // 一次拖动可能触发多次输入，按下时只需中断一次。
        if (!scrubbing) {
            scrubbing = true
            generation++
            cancelAnimationFrame(frame)
            video.value?.pause()
        }
        if (us !== undefined) setPosition(us)
    }

    /** 松手时从落点续播，原本暂停或拖到片尾时保持暂停。 */
    function finishScrub() {
        // change 和指针释放可能先后到达，只有第一次可以恢复播放。
        if (!scrubbing) return
        scrubbing = false
        const position = playheadUs.value
        if (!playing.value || document.hidden || position >= original.durationUs) {
            pause()
            return
        }

        // 在选段内拖动仍遵守原终点，拖出选段后改为自由播放原片。
        if (range && (position < range.startUs || position >= range.endUs)) range = undefined
        void resume()
    }

    /** 元数据就绪时恢复加载期间拖到的位置。 */
    function loaded() {
        // 片段草稿从播放器加载前就可以调整。
        ready.value = true
        if (video.value && playheadUs.value > 0) video.value.currentTime = playheadUs.value / 1_000_000
    }

    /** 直接从当前定位处播放，忽略被下一次操作打断的异步结果。 */
    async function resume() {
        // play 会等待定位后的画面可用，连续拖动时也能保留播放意图。
        const player = video.value
        if (!player || !ready.value) return
        const request = generation
        playing.value = true
        try {
            await player.play()
            if (request === generation) tick()
        } catch (error) {
            if (request !== generation) return
            pause()
            issue.value = errorMessage(error)
        }
    }

    /** 原片从当前位置播放，预览选段从宿主返回的起点播放到终点。 */
    async function play(selection?: ClipRange) {
        // 主动点击播放时才允许从片尾回到片头。
        if (!video.value || !ready.value) return
        pause()
        issue.value = ''
        if (selection) {
            // 等待选段校验期间若有拖动或暂停，不再覆盖新的播放位置。
            const request = generation
            try {
                const plan = await desktopApi.planClip(original.projectId, { ...selection })
                if (request !== generation || !plan.segments[0]) return
                range = plan.segments[0]
                setPosition(range.startUs)
            } catch (error) {
                if (request === generation) issue.value = errorMessage(error)
                return
            }
        } else if (video.value.ended || playheadUs.value >= original.durationUs) {
            setPosition(0)
        }
        await resume()
    }

    /** 无法解码时保留原片定位和独立导出入口。 */
    function fail() {
        // 不把预览失败解释成录制失败。
        pause()
        ready.value = false
        issue.value = '无法预览此视频，请定位原片检查文件或系统解码支持。'
    }

    /** 剪辑器被预选面板隐藏时暂停预览，保留当前播放位置。 */
    function pauseWhenHidden() {
        // 窗口重新显示时由用户决定是否继续播放。
        if (document.hidden) pause()
    }

    onMounted(async () => {
        document.addEventListener('visibilitychange', pauseWhenHidden)
        // 宿主返回当前工程专用的本地媒体地址。
        try {
            url.value = await desktopApi.previewURL(original.projectId)
        } catch (error) {
            issue.value = errorMessage(error)
        }
    })
    onUnmounted(() => {
        document.removeEventListener('visibilitychange', pauseWhenHidden)
        pause()
    })

    return {
        url,
        issue,
        ready,
        playing,
        playheadUs,
        loaded,
        seek,
        scrub,
        finishScrub,
        play,
        pause,
        sync,
        fail,
    }
}

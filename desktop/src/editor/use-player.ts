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
    let endUs: number | undefined
    let generation = 0

    /** 停止预览，并使在途的选区校验请求失效。 */
    function pause() {
        // 用户操作后不允许旧请求自动开始播放。
        generation++
        endUs = undefined
        cancelAnimationFrame(frame)
        video.value?.pause()
        playing.value = false
    }

    /** 用浏览器解码时钟更新播放头，选段播完即暂停。 */
    function sync() {
        // 静止画面也可能跨过切点，不依赖收到新的视频帧。
        const player = video.value
        if (!player || player.seeking) return
        const position = Math.round(player.currentTime * 1_000_000)
        if (endUs !== undefined && position >= endUs) {
            seek(endUs)
            return
        }
        playheadUs.value = Math.min(original.durationUs, position)
    }

    /** 播放期间持续检查终点，后台窗口另由 timeupdate 同步。 */
    function tick() {
        // 暂停和组件卸载时停止帧回调。
        sync()
        if (playing.value) frame = requestAnimationFrame(tick)
    }

    /** 暂停并把原片定位到指定的微秒位置。 */
    function seek(us: number) {
        // 拖动期间立即更新滑块，等待 seeked 后再用真实时间校准。
        pause()
        playheadUs.value = us
        if (video.value && ready.value) video.value.currentTime = us / 1_000_000
    }

    /** 元数据就绪时恢复加载期间拖到的位置。 */
    function loaded() {
        // 片段草稿从播放器加载前就可以调整。
        ready.value = true
        if (video.value && playheadUs.value > 0) video.value.currentTime = playheadUs.value / 1_000_000
    }

    /** 原片按当前位置继续，预览选段从宿主返回的起点播放到终点。 */
    async function play(selection?: ClipRange) {
        // 同一时刻只保留一个有效的播放请求。
        const player = video.value
        if (!player || !ready.value) return
        pause()
        const request = generation
        issue.value = ''
        try {
            if (selection) {
                const plan = await desktopApi.planClip(original.projectId, { ...selection })
                const segment = plan.segments[0]
                if (request !== generation || !segment) return
                endUs = segment.endUs
                player.currentTime = segment.startUs / 1_000_000
            } else if (player.ended || playheadUs.value >= original.durationUs) {
                player.currentTime = 0
            }

            // play 会等待定位后的画面可用，避免使用墙钟推算预览时间。
            await player.play()
            if (request !== generation) return
            playing.value = true
            tick()
        } catch (error) {
            if (request === generation) issue.value = errorMessage(error)
        }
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
        play,
        pause,
        sync,
        fail,
    }
}

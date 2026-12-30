<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Check, Copy, FolderOpen, Pause, Play, Scissors, SquarePlay, Volume2, VolumeOff } from 'lucide-vue-next'
import { currentWindow } from 'mygo-runtime'

import { desktopApi } from '../bridge'
import { errorMessage, formatRecordingInfo, formatTime } from '../format'
import ClipTimeline from './clip-timeline.vue'
import { useExport } from './use-export'
import { usePlayer } from './use-player'

import type { ClipRange, Original, RecordingSnapshot } from '../bridge'

const props = defineProps<{
    original: Original
    view: RecordingSnapshot
}>()

const {
    url,
    issue: playerIssue,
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
} = usePlayer(props.original)
const { job, completed, issue: exportIssue, pending, running, save, cancel } = useExport(props.original.projectId)
const fullRange: ClipRange = {
    startUs: 0,
    endUs: props.original.durationUs,
}

const isTrimming = ref(false)
const isMuted = ref(false)
const selection = ref<ClipRange>(fullRange)
const filePending = ref(false)
const fileIssue = ref('')

const filename = computed(() => props.original.path.split(/[\\/]/).pop())
const busy = computed(() => filePending.value || pending.value || running.value)
const issue = computed(() => fileIssue.value || exportIssue.value || job.value?.message || playerIssue.value)
const savedVideoId = computed(() => {
    // 未剪切或重置到全长时，直接使用录制完成时保存的文件。
    const { startUs, endUs } = selection.value
    if (startUs === 0 && endUs === props.original.durationUs) return props.original.projectId

    // 复制失败后允许重试，选区未变时复用已导出的片段。
    const clip = completed.value
    if (clip && clip.selection.startUs === startUs && clip.selection.endUs === endUs) return clip.jobId
})

/** 切换剪切工具，保留当前播放位置。 */
function toggleTrimming() {
    // 结束选段预览，取消剪切后恢复对原片的操作。
    pause()
    isTrimming.value = !isTrimming.value
    if (!isTrimming.value) selection.value = fullRange
}

/** 在系统中选中当前视频，或在确认成功后关闭预览窗口。 */
async function handleFile(id: string, action: 'reveal' | 'copy' | 'confirm') {
    // 文件操作只使用宿主返回的工程或导出任务标识。
    if (filePending.value) return
    filePending.value = true
    fileIssue.value = ''
    try {
        if (action === 'reveal') {
            await desktopApi.reveal(id)
            return
        }

        // 复制失败时保留窗口和已经保存的视频，方便再次操作。
        if (action === 'copy') await desktopApi.copyVideo(id)
        await currentWindow.close()
    } catch (error) {
        fileIssue.value = errorMessage(error)
    } finally {
        filePending.value = false
    }
}

/** 确认当前视频，只有尚未保存的选段需要导出。 */
function confirmVideo(shouldCopy: boolean) {
    // 暂停播放后按选区判断，播放头位置不改变导出范围。
    if (busy.value) return
    pause()
    fileIssue.value = ''
    if (savedVideoId.value) {
        void handleFile(savedVideoId.value, shouldCopy ? 'copy' : 'confirm')
    } else {
        void save(selection.value, shouldCopy)
    }
}

watch(completed, (clip) => {
    // 取消或失败时继续显示选区，只有成功生成文件才执行后续操作。
    if (clip) void handleFile(clip.jobId, clip.shouldCopy ? 'copy' : 'confirm')
})
</script>

<template>
    <header :title="original.path">
        <strong class="truncate">{{ filename }}</strong>
        <small>{{ formatRecordingInfo(original) }}</small>
    </header>

    <div class="screen">
        <video
            v-if="url"
            ref="video"
            :src="url"
            :muted="isMuted"
            preload="auto"
            playsinline
            :style="{ '--video-ratio': original.width / original.height }"
            @loadedmetadata="loaded"
            @timeupdate="sync"
            @seeked="sync"
            @ended="sync"
            @error="fail"
            @click="playing ? pause() : play()"
        ></video>
        <span v-if="!ready">{{ playerIssue ? '原片预览不可用' : '正在读取原片…' }}</span>
    </div>

    <section class="controls">
        <ClipTimeline
            v-model="selection"
            :inert="busy"
            :is-trimming="isTrimming"
            :duration-us="original.durationUs"
            :playhead-us="playheadUs"
            @seek="seek"
            @scrub="scrub"
            @finish-scrub="finishScrub"
        />
        <div class="row toolbar">
            <div class="row playback">
                <button
                    :disabled="!ready"
                    :aria-label="playing ? '暂停' : '播放原片'"
                    :title="playing ? '暂停' : '播放原片'"
                    class="transport"
                    @click="playing ? pause() : play()"
                >
                    <Pause
                        v-if="playing"
                        fill="currentColor"
                    />
                    <Play
                        v-else
                        fill="currentColor"
                    />
                </button>
                <button
                    v-if="original.hasAudio"
                    :aria-label="isMuted ? '取消预览静音' : '预览静音'"
                    :title="isMuted ? '取消预览静音' : '预览静音'"
                    @click="isMuted = !isMuted"
                >
                    <VolumeOff v-if="isMuted" />
                    <Volume2 v-else />
                </button>
                <span class="row time">
                    <strong>{{ formatTime(playheadUs, true) }}</strong>
                    <small>/ {{ formatTime(original.durationUs, true) }}</small>
                </span>
            </div>
            <div class="row actions">
                <button
                    v-if="isTrimming"
                    :disabled="!ready"
                    class="button"
                    @click="play(selection)"
                >
                    <SquarePlay />
                    预览选段
                </button>
                <button
                    :aria-expanded="isTrimming"
                    :disabled="busy"
                    class="button"
                    @click="toggleTrimming"
                >
                    <Scissors />
                    {{ isTrimming ? '取消剪切' : '剪切' }}
                </button>
                <button
                    :disabled="busy"
                    class="button"
                    @click="handleFile(savedVideoId ?? original.projectId, 'reveal')"
                >
                    <FolderOpen />
                    打开文件夹
                </button>
                <button
                    :disabled="busy"
                    :title="savedVideoId ? '复制视频文件并关闭预览' : '导出选段并复制视频文件'"
                    class="button"
                    @click="confirmVideo(true)"
                >
                    <Copy />
                    确认并复制
                </button>
                <button
                    v-if="running"
                    :disabled="pending"
                    class="button"
                    @click="cancel"
                >
                    取消导出 · {{ job?.percent }}%
                </button>
                <button
                    v-else
                    :disabled="busy"
                    :title="savedVideoId ? '视频已保存，关闭预览' : '另存选段为 MP4 并关闭预览'"
                    class="button primary"
                    @click="confirmVideo(false)"
                >
                    <Check />
                    确认
                </button>
            </div>
        </div>
    </section>
    <p
        v-if="issue || view.warning"
        class="notice"
        role="alert"
    >
        {{ issue || view.warning }}
    </p>
</template>

<style scoped>
header {
    display: grid;
    gap: 2px;
    text-align: center;
}

header small {
    font-size: 12px;
}

.screen {
    flex: 1;
    min-height: 108px;
    container-type: size;
    position: relative;
    display: grid;
    place-items: center;
}

video {
    /* 播放器只占原片画面的范围，窗口剩余空间沿用编辑器底色。 */
    width: min(100cqw, 100cqh * var(--video-ratio));
    aspect-ratio: var(--video-ratio);
    object-fit: contain;
    border-radius: var(--radius-large);
    box-shadow: 0 0 0 1px var(--border);
    cursor: pointer;
}

.screen span {
    position: absolute;
    padding: 6px 12px;
    border-radius: var(--radius-base);
    background: var(--surface);
    color: var(--muted);
}

.controls {
    display: grid;
    gap: 8px;
}

.toolbar {
    flex-wrap: wrap;
}

.actions {
    margin-left: auto;
    gap: 8px;
}

.actions .button {
    padding-inline: 9px;
}

.playback,
.time {
    gap: 6px;
}

.playback button {
    width: 36px;
    height: 36px;
}

.transport {
    color: var(--accent);
    background: var(--tint);
}

.time {
    margin-left: 4px;
    white-space: nowrap;
}
</style>

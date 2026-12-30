<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { Check, Copy, FolderOpen, Pause, Play, Scissors, Volume2, VolumeOff } from 'lucide-vue-next'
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

const clips = shallowRef<ClipRange[]>([])
const isMuted = ref(false)
const filePending = ref(false)
const fileIssue = ref('')

const filename = computed(() => props.original.path.split(/[\\/]/).pop())
const isTrimming = computed(() => clips.value.length > 0)
const busy = computed(() => filePending.value || pending.value || running.value)
const issue = computed(() => fileIssue.value || exportIssue.value || job.value?.message || playerIssue.value)

/** 切换剪切工具，保留当前播放位置。 */
function toggleTrimming() {
    // 初次剪切默认选中全片，取消时清空全部选区。
    pause()
    fileIssue.value = ''
    clips.value = isTrimming.value ? [] : [fullRange]
}

/** 在预览时定位或复制原片，确认完成后关闭窗口。 */
async function handleFile(action: 'reveal' | 'copy' | 'close') {
    // 系统操作完成前避免重复点击。
    if (filePending.value) return
    filePending.value = true
    fileIssue.value = ''
    try {
        // 在文件夹中选中原片后保留预览窗口。
        if (action === 'reveal') {
            await desktopApi.reveal(props.original.projectId)
            return
        }

        // 复制成功后才关闭预览，失败时可在原窗口重试。
        if (action === 'copy') {
            pause()
            await desktopApi.copyVideo(props.original.projectId)
        }
        await currentWindow.close()
    } catch (error) {
        fileIssue.value = errorMessage(error)
    } finally {
        filePending.value = false
    }
}

/** 确认原片或一次导出所有片段。 */
function confirmVideo() {
    // 每次编辑都会替换片段数组，重试关窗时不用重复导出同一批片段。
    if (busy.value) return
    pause()
    fileIssue.value = ''
    if (!isTrimming.value || completed.value === clips.value) void handleFile('close')
    else void save(clips.value)
}

watch(completed, (saved) => {
    // 取消或失败时保留选区，只有本窗口发起的导出全部成功才关窗。
    if (saved) void handleFile('close')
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
            v-model="clips"
            :inert="busy"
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
                    :aria-expanded="isTrimming"
                    :disabled="busy"
                    class="button"
                    @click="toggleTrimming"
                >
                    <Scissors />
                    {{ isTrimming ? '取消剪切' : '剪切' }}
                </button>
                <template v-if="!isTrimming">
                    <button
                        :disabled="busy"
                        class="button"
                        @click="handleFile('reveal')"
                    >
                        <FolderOpen />
                        打开文件夹
                    </button>
                    <button
                        :disabled="busy"
                        title="复制原片并关闭预览"
                        class="button"
                        @click="handleFile('copy')"
                    >
                        <Copy />
                        确认并复制
                    </button>
                </template>
                <button
                    v-if="running && job"
                    :disabled="pending"
                    class="button"
                    @click="cancel"
                >
                    取消导出
                    <span v-if="job.clipCount > 1">{{ job.clipIndex }}/{{ job.clipCount }}</span>
                    · {{ job.percent }}%
                </button>
                <button
                    v-else
                    :disabled="busy"
                    :title="isTrimming ? '将所有片段分别保存到原片所在目录' : '视频已保存，关闭预览'"
                    class="button primary"
                    @click="confirmVideo"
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

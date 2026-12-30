<script setup lang="ts">
import { computed, ref } from 'vue'
import { Check, Download, FolderOpen, Pause, Play, Scissors, SquarePlay, Volume2, VolumeOff } from 'lucide-vue-next'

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
const emit = defineEmits<{
    back: []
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
const { job, issue: exportIssue, pending, running, save, cancel } = useExport(props.original.projectId)
const fullRange: ClipRange = {
    startUs: 0,
    endUs: props.original.durationUs,
}

const isTrimming = ref(false)
const isMuted = ref(false)
const selection = ref<ClipRange>(fullRange)
const revealIssue = ref('')

const filename = computed(() => props.original.path.split(/[\\/]/).pop())
const selectedUs = computed(() => selection.value.endUs - selection.value.startUs)
const issue = computed(() => revealIssue.value || exportIssue.value || job.value?.message || playerIssue.value)
const metrics = computed(() => {
    // 当前会话失败时，上次原片和本次统计属于不同录制。
    if (props.view.sessionId !== props.original.sessionId) return ''
    const { startupUs, frames, maxGapUs, dropped } = props.view
    const rate = ((frames * 1_000_000) / props.original.durationUs).toFixed(1)
    return `首帧 ${Math.round(startupUs / 1000)} ms · 平均 ${rate} 帧/秒 · 最长间隔 ${(maxGapUs / 1000).toFixed(1)} ms · 丢帧 ${dropped}`
})

/** 在系统文件管理器定位用户指定的已完成文件。 */
async function reveal(id: string) {
    // 只传工程或任务标识，路径由宿主解析。
    revealIssue.value = ''
    try {
        await desktopApi.reveal(id)
    } catch (error) {
        revealIssue.value = errorMessage(error)
    }
}

/** 切换剪切工具，保留当前播放位置。 */
function toggleTrimming() {
    // 结束选段预览，取消剪切后恢复整段保存。
    pause()
    isTrimming.value = !isTrimming.value
    if (!isTrimming.value) selection.value = fullRange
}

/** 选择保存目录前暂停播放，保留本次导出选区。 */
function exportClip() {
    // 播放位置不会影响输出范围。
    pause()
    void save(selection.value)
}
</script>

<template>
    <header class="between">
        <button
            :disabled="running || pending"
            class="button"
            @click="emit('back')"
        >
            <Check />
            完成
        </button>
        <div
            :title="original.path"
            class="identity"
        >
            <strong class="truncate">{{ filename }}</strong>
            <small>{{ formatRecordingInfo(original) }}</small>
        </div>
        <button
            class="button"
            @click="reveal(original.projectId)"
        >
            <FolderOpen />
            定位原片
        </button>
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
        <div class="between">
            <div class="row">
                <button
                    :disabled="!ready"
                    :aria-label="playing ? '暂停' : '播放原片'"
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
                    class="transport"
                    @click="isMuted = !isMuted"
                >
                    <VolumeOff v-if="isMuted" />
                    <Volume2 v-else />
                </button>
                <strong>{{ formatTime(playheadUs, true) }}</strong>
                <small>/ {{ formatTime(original.durationUs, true) }}</small>
            </div>
            <button
                v-if="isTrimming"
                :disabled="!ready"
                class="button"
                @click="play(selection)"
            >
                <SquarePlay />
                预览选段
            </button>
        </div>
        <ClipTimeline
            v-model="selection"
            :is-trimming="isTrimming"
            :duration-us="original.durationUs"
            :playhead-us="playheadUs"
            @seek="seek"
            @scrub="scrub"
            @finish-scrub="finishScrub"
        />
    </section>

    <footer class="between">
        <div class="summary">
            <strong
                v-if="isTrimming"
                class="row"
            >
                <Scissors />
                已选 {{ formatTime(selectedUs, true) }}
                <small>另存为 H.264 MP4</small>
            </strong>
            <strong v-else>原片已保存</strong>
            <small v-if="running">正在导出 {{ job?.percent }}%</small>
            <small v-else-if="job?.state === 'canceled'">已取消导出，原片已保留</small>
            <small v-else-if="job?.state === 'completed'">已导出 · 用时 {{ (job.elapsedMs / 1000).toFixed(2) }} 秒</small>
            <small v-else>{{ metrics }}</small>
        </div>
        <div class="row">
            <button
                v-if="job?.state === 'completed'"
                :title="job.path"
                class="button"
                @click="reveal(job.jobId)"
            >
                <FolderOpen />
                定位成品
            </button>
            <button
                :aria-expanded="isTrimming"
                :disabled="running || pending"
                class="button"
                @click="toggleTrimming"
            >
                <Scissors />
                {{ isTrimming ? '取消剪切' : '剪切' }}
            </button>
            <button
                v-if="running"
                :disabled="pending"
                class="button"
                @click="cancel"
            >
                取消导出
            </button>
            <button
                v-else
                :disabled="pending"
                :title="isTrimming ? '另存选段为 MP4' : '另存完整录屏为 MP4'"
                class="button primary"
                @click="exportClip"
            >
                <Download />
                {{ isTrimming ? '导出选段' : '保存' }}
            </button>
        </div>
    </footer>
    <p
        v-if="issue || view.warning"
        class="notice"
        role="alert"
    >
        {{ issue || view.warning }}
    </p>
</template>

<style scoped>
.identity,
.summary {
    min-width: 0;
    display: grid;
    gap: 3px;
}

.identity {
    text-align: center;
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
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-large);
    padding: 12px 16px 8px;
    display: grid;
    gap: 10px;
}

.transport {
    color: var(--accent);
    background: var(--tint);
    width: 34px;
    height: 34px;
}

.summary svg {
    color: var(--accent);
}

footer .button {
    min-height: 39px;
}
</style>

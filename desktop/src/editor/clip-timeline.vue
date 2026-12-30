<script setup lang="ts">
import { computed } from 'vue'
import { ArrowLeftToLine, ArrowRightToLine, RotateCcw } from 'lucide-vue-next'

import { formatTime } from '../format'

import type { ClipRange } from '../bridge'

const props = defineProps<{
    isTrimming: boolean
    durationUs: number
    playheadUs: number
}>()
const selection = defineModel<ClipRange>({
    required: true,
})
const emit = defineEmits<{
    seek: [us: number]
    scrub: [us?: number]
    finishScrub: []
}>()

const style = computed(() => ({
    '--played': `${(props.playheadUs / props.durationUs) * 100}%`,
    '--start': `${(selection.value.startUs / props.durationUs) * 100}%`,
    '--end': `${(selection.value.endUs / props.durationUs) * 100}%`,
}))
const complete = computed(() => selection.value.startUs === 0 && selection.value.endUs === props.durationUs)

/** 方向键按毫秒微调，按住 Shift 可快速移动一秒。 */
function nudge(event: KeyboardEvent, edge?: keyof ClipRange) {
    // 避免原生滑块每次只移动一个微秒，时间文本没有可见变化。
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
    event.preventDefault()
    const position = edge ? selection.value[edge] : props.playheadUs
    const step = event.shiftKey ? 1_000_000 : 1_000
    const next = position + (event.key === 'ArrowLeft' ? -step : step)
    if (edge) setEdge(edge, next)
    else emit('scrub', Math.min(props.durationUs, Math.max(0, next)))
}

/** 在界面保留合法选区，拖动时立即显示对应原片画面。 */
function setEdge(edge: keyof ClipRange, value: number) {
    // 约束两端不交叉，允许选到最后一个微秒。
    const next = { ...selection.value }
    if (edge === 'startUs') {
        next.startUs = Math.max(0, Math.min(next.endUs - 1, value))
    } else {
        next.endUs = Math.min(props.durationUs, Math.max(next.startUs + 1, value))
    }
    selection.value = next
    emit('seek', next[edge])
}

/** 将滑块上的整数微秒同步到选区或播放头。 */
function handleInput(event: Event, edge?: keyof ClipRange) {
    // 播放头可在选区以外查看原片，不自动改动切点。
    const input = event.target as HTMLInputElement
    if (edge) {
        setEdge(edge, input.valueAsNumber)
        input.value = String(selection.value[edge])
    } else {
        emit('scrub', input.valueAsNumber)
    }
}

/** 恢复原片全长并返回片头。 */
function reset() {
    // 重置仅改变本地草稿。
    selection.value = {
        startUs: 0,
        endUs: props.durationUs,
    }
    emit('seek', 0)
}
</script>

<template>
    <section class="timeline">
        <div
            class="tracks"
            :style="style"
        >
            <input
                type="range"
                aria-label="原片播放位置"
                :aria-valuetext="formatTime(playheadUs, true)"
                min="0"
                :max="durationUs"
                step="1"
                :value="playheadUs"
                class="seek"
                @pointerdown.left="emit('scrub')"
                @input="handleInput($event)"
                @change="emit('finishScrub')"
                @pointerup="emit('finishScrub')"
                @pointercancel="emit('finishScrub')"
                @lostpointercapture="emit('finishScrub')"
                @keydown="nudge($event)"
                @keyup.left.right="emit('finishScrub')"
                @blur="emit('finishScrub')"
            />
            <div
                v-if="isTrimming"
                class="selection"
            >
                <input
                    type="range"
                    aria-label="片段起点"
                    :aria-valuetext="formatTime(selection.startUs, true)"
                    min="0"
                    :max="durationUs"
                    step="1"
                    :value="selection.startUs"
                    class="edge start"
                    @input="handleInput($event, 'startUs')"
                    @keydown="nudge($event, 'startUs')"
                />
                <input
                    type="range"
                    aria-label="片段终点"
                    :aria-valuetext="formatTime(selection.endUs, true)"
                    min="0"
                    :max="durationUs"
                    step="1"
                    :value="selection.endUs"
                    class="edge end"
                    @input="handleInput($event, 'endUs')"
                    @keydown="nudge($event, 'endUs')"
                />
            </div>
        </div>
        <div
            v-if="isTrimming"
            class="between"
        >
            <button
                :disabled="playheadUs >= selection.endUs"
                title="将播放头位置设为起点"
                @click="setEdge('startUs', playheadUs)"
            >
                <ArrowLeftToLine />
                设为起点
                <span>{{ formatTime(selection.startUs, true) }}</span>
            </button>
            <button
                :disabled="complete"
                class="muted"
                @click="reset"
            >
                <RotateCcw />
                重置
            </button>
            <button
                :disabled="playheadUs <= selection.startUs"
                title="将播放头位置设为终点"
                @click="setEdge('endUs', playheadUs)"
            >
                <span>{{ formatTime(selection.endUs, true) }}</span>
                设为终点
                <ArrowRightToLine />
            </button>
        </div>
    </section>
</template>

<style scoped>
.timeline {
    display: grid;
    gap: 8px;
}

.tracks {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    align-items: center;
    gap: 4px;
    margin-inline: 14px;
}

/* 轨道两端对齐滑块中心，和下方剪切选区共用同一时间刻度。 */
.tracks::before {
    --remaining: color-mix(in srgb, var(--border) 75%, var(--muted));
    content: '';
    grid-area: 1 / 1;
    height: 6px;
    border-radius: var(--radius-small);
    background: linear-gradient(to right, var(--accent) var(--played), var(--remaining) var(--played));
}

input {
    appearance: none;
    display: block;
    cursor: pointer;
    margin: 0;
    background: transparent;
}

.seek {
    grid-area: 1 / 1;
    width: calc(100% + 14px);
    margin-inline: -7px;
    padding: 0;
    height: 24px;
}

.seek::-webkit-slider-runnable-track {
    height: 14px;
    background: transparent;
}

.seek::-webkit-slider-thumb {
    appearance: none;
    box-sizing: border-box;
    width: 14px;
    height: 14px;
    border: 2px solid var(--accent);
    border-radius: var(--radius-large);
    background: white;
    box-shadow: 0 1px 4px rgb(0 0 0 / 25%);
}

.seek:is(:hover, :focus-visible, :active)::-webkit-slider-thumb {
    box-shadow: 0 0 0 4px color-mix(in srgb, var(--accent) 22%, transparent);
}

.selection {
    height: 30px;
    position: relative;
    background:
        repeating-linear-gradient(90deg, transparent 0 9px, var(--border) 9px 10px) center / 100% 10px no-repeat,
        var(--fill);
    border-radius: var(--radius-small);
}

.selection::before {
    content: '';
    position: absolute;
    inset: 0 calc(100% - var(--end)) 0 var(--start);
    background: color-mix(in srgb, var(--accent) 18%, transparent);
    border-block: 2px solid var(--accent);
}

.edge {
    pointer-events: none;
    width: calc(100% + 14px);
    position: absolute;
    inset: 0 -7px;
    height: 30px;
}

.edge::-webkit-slider-thumb {
    appearance: none;
    pointer-events: auto;
    cursor: ew-resize;
    width: 14px;
    height: 30px;
    background: linear-gradient(var(--surface), var(--surface)) center / 2px 12px no-repeat var(--accent);
    border-radius: var(--radius-small);
}

.start::-webkit-slider-thumb {
    transform: translateX(-50%);
}

.end::-webkit-slider-thumb {
    transform: translateX(50%);
}

button {
    padding: 5px 8px;
    font-size: 13px;
}

span {
    color: var(--accent);
    font-variant-numeric: tabular-nums;
}
</style>

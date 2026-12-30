<script setup lang="ts">
import { computed, ref, useTemplateRef, watch } from 'vue'
import { ArrowLeftToLine, ArrowRightToLine, Plus, RotateCcw, X } from 'lucide-vue-next'

import { formatTime } from '../format'

import type { ClipRange } from '../bridge'

const props = defineProps<{
    durationUs: number
    playheadUs: number
}>()
const clips = defineModel<ClipRange[]>({
    required: true,
})
const emit = defineEmits<{
    seek: [us: number]
    scrub: [us?: number]
    finishScrub: []
}>()

const clipList = useTemplateRef<HTMLDivElement>('clipList')
const activeIndex = ref(0)

const selection = computed(() => clips.value[activeIndex.value])
const complete = computed(() => selection.value?.startUs === 0 && selection.value.endUs === props.durationUs)
const played = computed(() => `${(props.playheadUs / props.durationUs) * 100}%`)
const orderedClips = computed(() => {
    // 草稿始终按添加顺序保存，拖动起点跨过其他片段时只改变显示序号。
    return clips.value
        .map((range, index) => ({
            index,
            ...range,
        }))
        .sort((a, b) => a.startUs - b.startUs)
        .map((clip, position) => ({
            ...clip,
            number: String(position + 1).padStart(2, '0'),
            time: `${formatTime(clip.startUs, true)} – ${formatTime(clip.endUs, true)}`,
            style: {
                left: `${(clip.startUs / props.durationUs) * 100}%`,
                width: `${((clip.endUs - clip.startUs) / props.durationUs) * 100}%`,
            },
        }))
})
const activePosition = computed(() => orderedClips.value.findIndex((clip) => clip.index === activeIndex.value))
const gaps = computed(() => {
    // 仅为新增片段寻找空白区域，已有片段即使重叠也可以各自调整。
    const ranges: ClipRange[] = []
    let startUs = 0
    for (const clip of orderedClips.value) {
        if (startUs < clip.startUs) {
            ranges.push({
                startUs,
                endUs: clip.startUs,
            })
        }
        startUs = Math.max(startUs, clip.endUs)
    }
    if (startUs < props.durationUs) {
        ranges.push({
            startUs,
            endUs: props.durationUs,
        })
    }
    return ranges
})

/** 切换当前片段并定位到起点。 */
function selectClip(index: number) {
    // 播放头与剪切手柄始终指向同一个片段。
    const clip = clips.value[index]
    if (!clip) return
    activeIndex.value = index
    emit('seek', clip.startUs)
}

/** 优先在播放头所在或之后的空白处添加片段，到片尾后从头查找。 */
function addClip() {
    // 播放头落在空白区域内时，从当前画面开始选取。
    const gap = gaps.value.find((range) => range.endUs > props.playheadUs) ?? gaps.value[0]
    if (!gap) return
    const startUs = props.playheadUs < gap.endUs ? Math.max(gap.startUs, props.playheadUs) : gap.startUs
    const clip = {
        startUs,
        endUs: gap.endUs,
    }

    // 追加后立即切换手柄，不改动之前的选区。
    activeIndex.value = clips.value.length
    clips.value = [...clips.value, clip]
    emit('seek', startUs)
}

/** 删除当前片段时选中时间轴上相邻的一段，最后一段删除后退出剪切。 */
function removeClip(index: number) {
    // 删除其他片段时保持当前画面和选区。
    if (index === activeIndex.value) {
        const neighbor = orderedClips.value[activePosition.value + 1] ?? orderedClips.value[activePosition.value - 1]
        if (neighbor) selectClip(neighbor.index)
    }
    if (index < activeIndex.value) activeIndex.value--
    clips.value = clips.value.filter((_, i) => i !== index)
}

/** 只替换正在调整的片段，保留其他片段的边界和添加顺序。 */
function updateSelection(range: ClipRange) {
    // 新数组和已提交的导出草稿彼此独立。
    const next = [...clips.value]
    next[activeIndex.value] = range
    clips.value = next
}

/** 方向键按毫秒微调，按住 Shift 可快速移动一秒。 */
function nudge(event: KeyboardEvent, edge?: keyof ClipRange) {
    // 避免原生滑块每次只移动一个微秒，时间文本没有可见变化。
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight') return
    event.preventDefault()
    const position = edge && selection.value ? selection.value[edge] : props.playheadUs
    const step = event.shiftKey ? 1_000_000 : 1_000
    const next = position + (event.key === 'ArrowLeft' ? -step : step)
    if (edge) setEdge(edge, next)
    else emit('scrub', Math.min(props.durationUs, Math.max(0, next)))
}

/** 在界面保留合法选区，拖动时立即显示对应原片画面。 */
function setEdge(edge: keyof ClipRange, value: number) {
    // 约束两端不交叉，允许选到最后一个微秒。
    if (!selection.value) return value
    const next = { ...selection.value }
    if (edge === 'startUs') {
        next.startUs = Math.max(0, Math.min(next.endUs - 1, value))
    } else {
        next.endUs = Math.min(props.durationUs, Math.max(next.startUs + 1, value))
    }
    updateSelection(next)
    emit('seek', next[edge])
    return next[edge]
}

/** 将滑块上的整数微秒同步到选区或播放头。 */
function handleInput(event: Event, edge?: keyof ClipRange) {
    // 播放头可在选区以外查看原片，不自动改动切点。
    const input = event.target as HTMLInputElement
    if (edge) {
        input.value = String(setEdge(edge, input.valueAsNumber))
    } else {
        emit('scrub', input.valueAsNumber)
    }
}

/** 将当前片段恢复至原片全长并返回片头。 */
function reset() {
    // 其他片段保持原来的起止位置。
    updateSelection({
        startUs: 0,
        endUs: props.durationUs,
    })
    emit('seek', 0)
}

watch(
    activePosition,
    (position) => {
        // 取消剪切后重置索引，重新进入时从第一段开始。
        if (position < 0) {
            activeIndex.value = 0
            return
        }

        // 新增或重新排序后让当前片段始终出现在列表的可见范围内。
        clipList.value?.children[position]?.scrollIntoView({
            block: 'nearest',
            inline: 'nearest',
        })
    },
    {
        flush: 'post',
    },
)
</script>

<template>
    <section class="timeline">
        <div
            class="tracks"
            :style="{ '--played': played }"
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
                v-if="selection"
                class="selection"
            >
                <button
                    v-for="clip in orderedClips"
                    :key="clip.index"
                    :aria-label="`片段 ${clip.number}，${clip.time}`"
                    :aria-pressed="clip.index === activeIndex"
                    :title="`片段 ${clip.number} · ${clip.time}`"
                    class="band"
                    :style="clip.style"
                    @click="selectClip(clip.index)"
                >
                    <span>{{ clip.number }}</span>
                </button>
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
            v-if="selection"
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
                title="将当前片段恢复为原片全长"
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
        <div
            v-if="selection"
            class="row"
        >
            <div
                ref="clipList"
                role="group"
                aria-label="按导出顺序排列的片段"
                class="row clip-list"
            >
                <div
                    v-for="clip in orderedClips"
                    :key="clip.index"
                    class="row clip"
                    :class="{ active: clip.index === activeIndex }"
                >
                    <button
                        :aria-pressed="clip.index === activeIndex"
                        class="select"
                        @click="selectClip(clip.index)"
                    >
                        <strong>{{ clip.number }}</strong>
                        {{ clip.time }}
                    </button>
                    <button
                        :aria-label="`删除片段 ${clip.number}`"
                        :title="`删除片段 ${clip.number}`"
                        class="remove"
                        @click="removeClip(clip.index)"
                    >
                        <X />
                    </button>
                </div>
            </div>
            <small v-if="clips.length === 1 && complete">调整起点或终点后可添加片段</small>
            <button
                :disabled="!gaps.length"
                :title="gaps.length ? '在空白区域添加片段' : '请先调整起止点，留出未选中的区域'"
                class="button add"
                @click="addClip"
            >
                <Plus />
                添加片段
            </button>
        </div>
    </section>
</template>

<style scoped>
.timeline {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: 8px;
    min-width: 0;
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

.band {
    position: absolute;
    inset-block: 0;
    container-type: inline-size;
    overflow: hidden;
    border: 1px solid var(--muted);
    border-radius: var(--radius-small);
    background: color-mix(in srgb, var(--accent) 10%, var(--fill));
    color: var(--muted);
    font-size: 12px;
}

.band:enabled:hover {
    color: var(--text);
    background: var(--tint);
}

.band[aria-pressed='true'] {
    z-index: 1;
    color: var(--accent);
    background: color-mix(in srgb, var(--accent) 18%, var(--fill));
    border-block: 2px solid var(--accent);
    border-inline: 0;
}

/* 过窄的选区仍可通过下方列表定位，避免编号被手柄遮挡。 */
@container (width < 48px) {
    .band span {
        display: none;
    }
}

.edge {
    z-index: 2;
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

.between button {
    padding: 5px 8px;
    font-size: 13px;
}

.between span {
    color: var(--accent);
    font-variant-numeric: tabular-nums;
}

.clip-list {
    flex: 1;
    overflow-x: auto;
    gap: 6px;
    padding-block: 2px;
}

.clip {
    flex: none;
    gap: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius-base);
    background: var(--surface);
    color: var(--muted);
    font-size: 12px;
}

.clip.active {
    color: var(--text);
    background: var(--tint);
    border-color: var(--accent);
}

.clip.active strong {
    color: var(--accent);
}

.clip button {
    height: 30px;
    border-radius: var(--radius-small);
    outline-offset: -2px;
}

.select {
    padding-inline: 9px 5px;
}

.remove {
    width: 28px;
    color: var(--muted);
}

.remove:hover {
    color: var(--danger);
}

.remove svg {
    width: 14px;
    height: 14px;
}

.add {
    padding-inline: 10px;
    color: var(--accent);
    font-size: 13px;
}
</style>

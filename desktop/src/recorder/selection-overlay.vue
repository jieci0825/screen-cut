<script setup lang="ts">
import { computed, ref, shallowRef, useTemplateRef } from 'vue'

import { formatDimensions } from '../format'

import type { Region, Source } from '../bridge'

type Point = Pick<Region, 'x' | 'y'>
type Drag = {
    id: number
    origin: Point
    before?: Region
    handle: string
}

const props = defineProps<{
    mode: 'display' | 'region' | 'window'
    screen: Source
    windows: Source[]
}>()
const region = defineModel<Region>('region')
const windowId = defineModel<string>('windowId', {
    required: true,
})
const emit = defineEmits<{
    dragging: [active: boolean]
}>()

const MIN_SIZE = 32
const HANDLES = ['nw', 'n', 'ne', 'e', 'se', 's', 'sw', 'w']
const desktop = useTemplateRef<HTMLDivElement>('desktop')
const drag = shallowRef<Drag>()
const draft = shallowRef<Region>()
const hovered = shallowRef<Source>()
const tooSmall = ref(false)

const target = computed(() => props.windows.find((item) => item.id === windowId.value) ?? hovered.value)
const frame = computed<Region | undefined>(() => {
    const screen = props.screen
    if (props.mode === 'region') return draft.value ?? region.value
    if (props.mode === 'display') {
        return {
            x: 0,
            y: 0,
            width: screen.width,
            height: screen.height,
        }
    }

    // 跨屏窗口仅在本屏显示可见交集，录制仍保留整个独立窗口。
    const item = target.value
    if (!item) return
    const x = Math.max(0, item.x - screen.x)
    const y = Math.max(0, item.y - screen.y)
    const width = Math.min(screen.width, item.x + item.width - screen.x) - x
    const height = Math.min(screen.height, item.y + item.height - screen.y) - y
    if (width > 0 && height > 0) {
        return {
            x,
            y,
            width,
            height,
        }
    }
})
const frameStyle = computed(() => {
    const rect = frame.value
    if (!rect) return
    const { width, height } = props.screen
    return {
        left: (rect.x / width) * 100 + '%',
        top: (rect.y / height) * 100 + '%',
        width: (rect.width / width) * 100 + '%',
        height: (rect.height / height) * 100 + '%',
    }
})
const hint = computed(() => {
    if (props.mode === 'window') return target.value?.name || '点击要录制的窗口，或从面板的列表中选择'
    if (props.mode === 'display') return ''
    if (tooSmall.value) return '选区太小，请重新拖动框选'
    if (!frame.value) return '拖动鼠标框选录制区域'
    return formatDimensions(frame.value, props.screen.scale) + ' px'
})

/** 将鼠标位置换算到显示器内，整个拖动过程都使用同一套采集坐标。 */
function pointAt(event: PointerEvent): Point {
    // 面板覆盖整个显示器，按实际宽高换算以兼容不同的 DPI 缩放。
    const bounds = desktop.value!.getBoundingClientRect()
    const { width, height } = props.screen
    return {
        x: Math.max(0, Math.min(width, Math.round(((event.clientX - bounds.left) / bounds.width) * width))),
        y: Math.max(0, Math.min(height, Math.round(((event.clientY - bounds.top) / bounds.height) * height))),
    }
}

/** 按桌面前后顺序命中第一个包含鼠标的窗口。 */
function windowAt(point: Point) {
    // 来源列表为全局桌面坐标，副屏原点可以为负数。
    const x = props.screen.x + point.x
    const y = props.screen.y + point.y
    return props.windows.find((item) => x >= item.x && x < item.x + item.width && y >= item.y && y < item.y + item.height)
}

/** 点击窗口立即选中，区域模式则开始绘制、平移或调整边界。 */
function begin(event: PointerEvent) {
    // 只接受单个主指针，右键和额外触点不改变当前范围。
    if (event.button !== 0 || !event.isPrimary || drag.value) return
    const origin = pointAt(event)
    if (props.mode === 'window') {
        hovered.value = windowAt(origin)
        windowId.value = hovered.value?.id ?? ''
        return
    }
    if (props.mode !== 'region') return

    // 捕捉指针，拖动经过悬浮面板或到达屏幕边缘时仍能正确结束。
    const handle = (event.target as HTMLElement).dataset.handle || 'draw'
    desktop.value?.setPointerCapture(event.pointerId)
    drag.value = {
        id: event.pointerId,
        origin,
        before: region.value,
        handle,
    }
    tooSmall.value = false
    emit('dragging', true)
    update(event)
}

/** 计算可反向框选的矩形，移动和八个控制点都不会越出当前屏幕。 */
function update(event: PointerEvent) {
    // 未点击前仅高亮窗口，悬停本身不会启用录制按钮。
    if (props.mode === 'window' && !windowId.value) {
        hovered.value = windowAt(pointAt(event))
        return
    }
    const current = drag.value
    if (!current || current.id !== event.pointerId) return
    const { before, origin, handle } = current
    const { width, height } = props.screen
    const point = pointAt(event)
    const dx = point.x - origin.x
    const dy = point.y - origin.y
    if (!before || handle === 'draw') {
        draft.value = {
            x: Math.min(point.x, origin.x),
            y: Math.min(point.y, origin.y),
            width: Math.abs(dx),
            height: Math.abs(dy),
        }
        return
    }

    // 平移保留原尺寸，缩放保留对侧锚点和最小可录制范围。
    if (handle === 'move') {
        draft.value = {
            ...before,
            x: Math.max(0, Math.min(width - before.width, before.x + dx)),
            y: Math.max(0, Math.min(height - before.height, before.y + dy)),
        }
        return
    }
    let { x, y } = before
    let right = x + before.width
    let bottom = y + before.height
    if (handle.includes('w')) x = Math.max(0, Math.min(right - MIN_SIZE, x + dx))
    if (handle.includes('n')) y = Math.max(0, Math.min(bottom - MIN_SIZE, y + dy))
    if (handle.includes('e')) right = Math.min(width, Math.max(x + MIN_SIZE, right + dx))
    if (handle.includes('s')) bottom = Math.min(height, Math.max(y + MIN_SIZE, bottom + dy))
    draft.value = {
        x,
        y,
        width: right - x,
        height: bottom - y,
    }
}

/** 松手时提交有效选区，中断或误点时保留已有选区。 */
function finish(event: PointerEvent) {
    // 指针捕获丢失可能跟在 pointerup 之后，只有首次结束生效。
    const current = drag.value
    if (!current || current.id !== event.pointerId) return
    if (event.type === 'pointerup') update(event)
    // 拖动期间只更新本地预览，避免松手时读到尚未回传的上一帧坐标。
    const rect = draft.value
    if (event.type === 'pointerup' && rect) {
        if (rect.width >= MIN_SIZE && rect.height >= MIN_SIZE) {
            region.value = rect
        } else {
            tooSmall.value = !current.before
        }
    }
    draft.value = undefined
    drag.value = undefined
    emit('dragging', false)
}
</script>

<template>
    <div
        ref="desktop"
        aria-hidden="true"
        class="desktop"
        :class="[mode, { dimmed: !frame }]"
        @pointerdown="begin"
        @pointermove="update"
        @pointerup="finish"
        @pointercancel="finish"
        @lostpointercapture="finish"
        @pointerleave="hovered = undefined"
        @contextmenu.prevent
    >
        <div
            v-if="frame"
            data-handle="move"
            class="frame"
            :style="frameStyle"
        >
            <template v-if="mode === 'region'">
                <span
                    v-for="edge in HANDLES"
                    :key="edge"
                    :data-handle="edge"
                    class="handle"
                    :class="edge"
                ></span>
            </template>
        </div>
        <span
            v-if="hint"
            class="hint truncate"
        >
            {{ hint }}
        </span>
    </div>
</template>

<style scoped>
.desktop {
    position: fixed;
    inset: 0;
    overflow: hidden;
    touch-action: none;
    background: rgb(0 0 0 / 1%);
}

.dimmed {
    background: rgb(4 11 23 / 30%);
}

.frame {
    position: absolute;
    box-shadow: 0 0 0 200vmax rgb(4 11 23 / 44%);
    outline: 2px solid var(--accent);
    outline-offset: -2px;
}

.window,
.region {
    cursor: crosshair;
}

.window .frame {
    background: rgb(64 159 255 / 12%);
}

.region .frame {
    cursor: move;
    outline: 2px dashed white;
    box-shadow: 0 0 0 200vmax rgb(4 11 23 / 44%), inset 0 0 0 2px rgb(0 0 0 / 35%);
}

.handle {
    position: absolute;
    top: 0;
    left: 0;
    width: 20px;
    height: 20px;
    display: grid;
    place-items: center;
    transform: translate(-50%, -50%);
}

.handle::after {
    content: '';
    width: 8px;
    height: 8px;
    background: #44a6fa;
    border: 2px solid white;
    border-radius: var(--radius-base);
    box-shadow: 0 1px 4px rgb(0 0 0 / 35%);
}

.n,
.s {
    left: 50%;
    cursor: ns-resize;
}

.e,
.w {
    top: 50%;
    cursor: ew-resize;
}

.ne,
.se,
.e {
    left: 100%;
}

.sw,
.se,
.s {
    top: 100%;
}

.nw,
.se {
    cursor: nwse-resize;
}

.ne,
.sw {
    cursor: nesw-resize;
}

.hint {
    position: absolute;
    top: 7vh;
    left: 50%;
    transform: translateX(-50%);
    max-width: 65vw;
    padding: 6px 12px;
    color: white;
    font-size: 13px;
    font-weight: 550;
    background: rgb(25 28 35 / 86%);
    border: 1px solid var(--border);
    border-radius: var(--radius-base);
    box-shadow: 0 3px 16px rgb(0 0 0 / 14%);
    pointer-events: none;
}
</style>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, useTemplateRef, watch } from 'vue'
import {
    AppWindow,
    Check,
    ChevronDown,
    Clock3,
    Frame,
    Gauge,
    GripVertical,
    Monitor,
    RectangleHorizontal,
    RefreshCw,
    Scan,
    ShieldCheck,
    Timer,
    X,
} from 'lucide-vue-next'
import { currentWindow } from 'mygo-runtime'

import { desktopApi } from '../bridge'
import { errorMessage, formatDimensions } from '../format'
import SelectionOverlay from './selection-overlay.vue'
import { useCaptureOptions } from './use-capture-options'
import WindowList from './window-list.vue'

import type { Catalog, Region, Source } from '../bridge'

type Mode = (typeof MODES)[number]['id']
type PanelPosition = {
    left: string
    top: string
}

const EMPTY_REGION: Region = {
    x: 0,
    y: 0,
    width: 0,
    height: 0,
}
const MODES = [
    {
        id: 'display',
        name: '全屏',
        icon: Monitor,
    },
    {
        id: 'region',
        name: '选区',
        icon: Scan,
    },
    {
        id: 'window',
        name: '窗口',
        icon: AppWindow,
    },
] as const

const appName = document.title
const panel = useTemplateRef<HTMLElement>('panel')
const catalog = shallowRef<Catalog>()
const mode = ref<Mode>('display')
const displayId = ref('')
const windowId = ref('')
const region = ref<Region>()
const choosingWindow = ref(false)
const dragging = ref(false)
const loading = ref(false)
const pending = ref(false)
const issue = ref('')
const position = ref<PanelPosition>()
let offset: Pick<Region, 'x' | 'y'> | undefined

const { options, switches } = useCaptureOptions(catalog, mode)
const screen = computed(() => catalog.value?.displays.find((item) => item.id === displayId.value))
const selected = computed(() => catalog.value?.windows.find((item) => item.id === windowId.value))
const target = computed(() => (mode.value === 'window' ? selected.value : screen.value))
const size = computed(() => {
    // 预选尺寸显示来源的实际像素范围，编码器会按设备上限等比适配。
    const source = target.value
    const bounds = mode.value === 'region' ? region.value : source
    if (!source || !bounds) return '—'
    return formatDimensions(bounds, source.scale)
})
const canStart = computed(() => {
    if (loading.value || pending.value || dragging.value || !catalog.value?.granted || !target.value) return false
    return mode.value !== 'region' || !!region.value
})
const hint = computed(() => {
    if (choosingWindow.value) return '也可以直接点击桌面上的窗口'
    if (mode.value === 'region') return region.value ? '拖动选区移动，拖动控制点调整大小' : '在屏幕上拖动框选'
    if (mode.value === 'window') return selected.value ? '仅录制所选窗口，可被其他窗口遮挡' : '点击桌面窗口或从列表选择'
    return '录制当前显示器的全部画面'
})

/** 读取可用来源，刷新后必须重新选择窗口或区域。 */
async function refresh(requestAccess = false) {
    // 只在用户主动授权时调用系统权限入口。
    if (loading.value || pending.value) return
    loading.value = true
    issue.value = ''
    try {
        if (requestAccess) await desktopApi.requestAccess()
        const next = await desktopApi.sources()
        catalog.value = next
        displayId.value = next.displayId
        windowId.value = ''
        region.value = undefined
        if (next.granted && !screen.value) issue.value = '未找到当前显示器，请重新打开录制面板。'
    } catch (error) {
        catalog.value = undefined
        issue.value = errorMessage(error)
    } finally {
        loading.value = false
    }
}

/** 移动整个面板，切换成功后才使用新显示器的选区坐标。 */
async function switchDisplay(id: string) {
    // 已有的窗口和矩形不能自动应用到另一块屏幕。
    if (loading.value || pending.value || id === displayId.value) return
    loading.value = true
    issue.value = ''
    try {
        await desktopApi.selectDisplay(id)
        displayId.value = id
        region.value = undefined
        windowId.value = ''
        resetPosition()
    } catch (error) {
        issue.value = errorMessage(error)
    } finally {
        loading.value = false
    }
}

/** 模式切换保留本屏上已明确选中的目标，重新进入时仍可调整。 */
function selectMode(next: Mode) {
    // 点击已经选中的窗口模式也可以展开列表。
    choosingWindow.value = next === 'window' && mode.value === next && !choosingWindow.value
    mode.value = next
    issue.value = ''
}

/** 点击窗口列表中的任一项，切换到窗口中心所在的显示器。 */
async function selectWindow(item: Source) {
    // 跨屏窗口仍按完整窗口录制，不把高亮交集当作录制范围。
    const x = item.x + item.width / 2
    const y = item.y + item.height / 2
    const display = catalog.value?.displays.find(
        (entry) => x >= entry.x && x < entry.x + entry.width && y >= entry.y && y < entry.y + entry.height,
    )
    if (display && display.id !== displayId.value) {
        await switchDisplay(display.id)
        if (display.id !== displayId.value) return
    }
    windowId.value = item.id
    choosingWindow.value = false
}

/** 交给宿主启动采集，面板关闭不会中止已提交的会话。 */
async function startRecording() {
    // 点击开始时再提交未被平台限制的选项，禁止无效选区回退为全屏。
    if (!canStart.value || !target.value) return
    pending.value = true
    issue.value = ''
    try {
        await desktopApi.start({
            mode: mode.value,
            sourceId: target.value.id,
            region: mode.value === 'region' && region.value ? region.value : EMPTY_REGION,
            ...options.value,
        })
    } catch (error) {
        issue.value = errorMessage(error)
        pending.value = false
    }
}

/** 按住抓手时只移动控制面板，不改变录制范围。 */
function beginMove(event: PointerEvent) {
    // 以点击位置为锚点，避免从居中定位切到绝对定位时跳动。
    if (event.button !== 0 || !event.isPrimary || !panel.value) return
    const rect = panel.value.getBoundingClientRect()
    offset = {
        x: event.clientX - rect.left,
        y: event.clientY - rect.top,
    }
    const handle = event.currentTarget as HTMLElement
    handle.setPointerCapture(event.pointerId)
}

/** 把拖动的控制面板限制在可见桌面内，始终能点击关闭。 */
function movePanel(event: PointerEvent) {
    // 预留少量边距，避免面板贴住屏幕边缘。
    if (!offset || !panel.value) return
    const rect = panel.value.getBoundingClientRect()
    position.value = {
        left: Math.max(8, Math.min(innerWidth - rect.width - 8, event.clientX - offset.x)) + 'px',
        top: Math.max(8, Math.min(innerHeight - rect.height - 8, event.clientY - offset.y)) + 'px',
    }
}

/** 更换屏幕时恢复面板默认位置。 */
function resetPosition() {
    // 上一显示器的面板位置可能超出当前桌面。
    offset = undefined
    position.value = undefined
}

/** Esc 只取消预选，不向录制会话发送停止命令。 */
function cancel(event: KeyboardEvent) {
    // 避免系统面板和页面同时响应一次 Esc。
    if (event.key !== 'Escape') return
    event.preventDefault()
    void currentWindow.close()
}

watch(windowId, (value) => {
    if (value) choosingWindow.value = false
})
onMounted(() => {
    window.addEventListener('keydown', cancel)
    window.addEventListener('resize', resetPosition)
    void refresh()
})
onUnmounted(() => {
    window.removeEventListener('keydown', cancel)
    window.removeEventListener('resize', resetPosition)
})
</script>

<template>
    <SelectionOverlay
        v-if="catalog?.granted && screen && !loading"
        :key="mode + displayId"
        v-model:region="region"
        v-model:window-id="windowId"
        :mode="mode"
        :screen="screen"
        :windows="catalog.windows"
        @dragging="dragging = $event"
    />
    <div
        v-else
        class="backdrop"
    ></div>

    <section
        ref="panel"
        aria-label="录制设置"
        class="panel"
        :class="{
            placed: position,
            dragging,
        }"
        :style="position"
        @contextmenu.prevent
    >
        <header class="toolbar">
            <div
                title="拖动面板"
                class="grip"
                @pointerdown="beginMove"
                @pointermove="movePanel"
                @lostpointercapture="offset = undefined"
            >
                <GripVertical />
            </div>
            <div
                role="group"
                aria-label="录制方式"
                class="modes"
            >
                <button
                    v-for="item in MODES"
                    :key="item.id"
                    :aria-pressed="mode === item.id"
                    :disabled="loading || pending"
                    @click="selectMode(item.id)"
                >
                    <component :is="item.icon" />
                    {{ item.name }}
                </button>
            </div>

            <button
                v-if="mode === 'window' && screen"
                :title="selected?.name || '搜索应用或窗口'"
                :aria-expanded="choosingWindow"
                :disabled="loading || pending"
                class="source"
                @click="choosingWindow = !choosingWindow"
            >
                <span class="truncate">{{ selected?.name || '选择窗口' }}</span>
                <ChevronDown :class="{ flipped: choosingWindow }" />
            </button>
            <label
                v-else-if="catalog && screen"
                :title="screen.name"
                class="source"
            >
                <span class="truncate">{{ screen.name }}</span>
                <template v-if="catalog.displays.length > 1">
                    <ChevronDown />
                    <select
                        :value="displayId"
                        :disabled="loading || pending"
                        aria-label="选择显示器"
                        @change="switchDisplay(($event.target as HTMLSelectElement).value)"
                    >
                        <option
                            v-for="(item, index) in catalog.displays"
                            :key="item.id"
                            :value="item.id"
                        >
                            {{ index + 1 }} · {{ item.name }} ({{ formatDimensions(item, item.scale) }})
                        </option>
                    </select>
                </template>
            </label>
            <span
                v-else
                class="source"
            ></span>
            <button
                :disabled="loading || pending"
                aria-label="刷新录制来源"
                title="刷新录制来源"
                class="icon"
                @click="refresh()"
            >
                <RefreshCw />
            </button>
            <button
                aria-label="取消录制"
                title="取消录制 (Esc)"
                class="icon"
                @click="currentWindow.close()"
            >
                <X />
            </button>
        </header>

        <div
            v-if="loading"
            class="empty message"
        >
            正在读取显示器和窗口…
        </div>
        <div
            v-else-if="!catalog || !catalog.granted || !screen"
            class="empty message"
        >
            <ShieldCheck />
            <template v-if="catalog && !catalog.granted">
                <strong>允许 {{ appName }} 录制屏幕</strong>
                <small>请在系统设置中允许屏幕录制，按系统提示重新打开应用。</small>
                <button
                    class="button primary"
                    @click="refresh(true)"
                >
                    授权录屏
                </button>
            </template>
            <template v-else>
                <p role="alert">{{ issue || '暂无可用的录制来源' }}</p>
                <button
                    class="button primary"
                    @click="refresh()"
                >
                    重新读取
                </button>
            </template>
        </div>
        <template v-else>
            <WindowList
                v-if="choosingWindow"
                :windows="catalog.windows"
                :selected-id="windowId"
                @select="selectWindow"
            />
            <div
                v-else
                class="controls"
            >
                <div class="switches">
                    <button
                        v-for="item in switches"
                        :key="item.label"
                        :title="item.unavailable || item.label"
                        role="switch"
                        :aria-checked="item.checked"
                        :disabled="pending || !!item.unavailable"
                        @click="item.toggle"
                    >
                        <component :is="item.icon" />
                        {{ item.label }}
                        <span class="check">
                            <Check v-if="item.checked" />
                        </span>
                    </button>
                </div>
                <div class="details">
                    <div title="录制范围的像素尺寸">
                        <Frame />
                        尺寸
                        <strong>{{ size }}</strong>
                    </div>
                    <div
                        aria-disabled="true"
                        title="当前录制帧率上限为 30 FPS，暂不支持调整"
                    >
                        <Gauge />
                        帧率
                        <span>30 FPS</span>
                    </div>
                    <div
                        aria-disabled="true"
                        title="按来源和编码上限自动适配，暂不支持调整"
                    >
                        <RectangleHorizontal />
                        分辨率
                        <span>自动</span>
                    </div>
                    <div
                        aria-disabled="true"
                        title="暂不支持定时录制"
                        class="unavailable"
                    >
                        <Clock3 />
                        定时录制
                        <span>暂未开放</span>
                    </div>
                    <div
                        aria-disabled="true"
                        title="暂不支持倒计时"
                        class="unavailable"
                    >
                        <Timer />
                        倒计时
                        <span>暂未开放</span>
                    </div>
                </div>
                <div class="action">
                    <button
                        :disabled="!canStart"
                        aria-label="开始录制"
                        @click="startRecording"
                    >
                        <span class="record-dot"></span>
                        {{ pending ? '正在启动' : '开始录制' }}
                    </button>
                </div>
            </div>

            <footer>
                <div class="between">
                    <span>{{ hint }}</span>
                    <span>Esc 取消</span>
                </div>
                <p v-if="!choosingWindow && options.systemAudio">
                    会录入其他应用的声音。{{ options.microphone ? '建议戴耳机，减少回声。' : '' }}
                </p>
                <p v-if="!choosingWindow && options.showKeys">按键会显示在原片中，请注意密码等敏感信息。</p>
                <p
                    v-if="issue"
                    role="alert"
                    class="notice"
                >
                    {{ issue }}
                </p>
            </footer>
        </template>
    </section>
</template>

<style scoped>
.backdrop {
    position: fixed;
    inset: 0;
    background: rgb(4 11 23 / 20%);
}

.panel {
    position: fixed;
    left: 50%;
    bottom: clamp(12px, min(8vh, 100vh - 340px), 84px);
    transform: translateX(-50%);
    width: min(540px, calc(100vw - 16px));
    max-height: calc(100vh - 32px);
    overflow: auto;
    font-size: 13px;
    line-height: 1.45;
    color: var(--text);
    background: rgb(33 36 42 / 96%);
    border: 1px solid rgb(255 255 255 / 24%);
    border-radius: var(--radius-large);
    box-shadow: 0 2px 6px rgb(0 0 0 / 16%), 0 14px 50px rgb(0 0 0 / 34%);
    transition: opacity 100ms;
}

.placed {
    bottom: auto;
    transform: none;
}

.dragging {
    opacity: 0;
    pointer-events: none;
}

.toolbar,
.modes,
.source,
.switches button,
.details > div,
.check,
.grip {
    display: flex;
    align-items: center;
}

.toolbar {
    padding: 9px 10px 9px 4px;
    gap: 4px;
    border-bottom: 1px solid var(--border);
}

.grip {
    height: 32px;
    justify-content: center;
    color: var(--muted);
    padding-inline: 2px;
    cursor: grab;
    touch-action: none;
}

.grip:active {
    cursor: grabbing;
}

.modes {
    padding: 3px;
    background: rgb(0 0 0 / 23%);
    border-radius: var(--radius-large);
    gap: 2px;
}

.modes button {
    min-height: 28px;
    padding: 0 11px;
    color: var(--muted);
    gap: 5px;
}

.modes [aria-pressed='true'] {
    color: white;
    background: #505762;
    box-shadow: 0 1px 2px rgb(0 0 0 / 20%), inset 0 1px rgb(255 255 255 / 12%);
}

.source {
    position: relative;
    flex: 1;
    min-width: 0;
    justify-content: center;
    margin-inline: 4px;
    padding: 5px 8px;
    font-size: 12px;
    gap: 4px;
    color: var(--muted);
}

.source svg {
    width: 14px;
}

.flipped {
    transform: rotate(180deg);
}

.source:has(select):hover {
    background: var(--fill);
    border-radius: var(--radius-base);
}

.source:focus-within {
    outline: 2px solid var(--accent);
    border-radius: var(--radius-base);
}

.source select {
    position: absolute;
    inset: 0;
    width: 100%;
    opacity: 0;
    cursor: pointer;
}

.icon {
    flex: none;
    width: 28px;
    height: 28px;
}

.icon svg {
    width: 16px;
    height: 16px;
}

.message {
    padding: 20px;
    min-height: 168px;
    gap: 9px;
}

.message > svg {
    width: 27px;
    height: 27px;
    color: var(--accent);
}

.controls {
    display: grid;
    grid-template-columns: 1fr 1.1fr 94px;
    padding: 12px 0;
    min-height: 184px;
}

.switches,
.details {
    display: grid;
    align-items: stretch;
    padding-inline: 10px;
    border-right: 1px solid var(--border);
}

.switches button,
.details > div {
    justify-content: start;
    padding-inline: 8px;
    gap: 8px;
    white-space: nowrap;
    font-weight: 450;
}

.check {
    margin-left: auto;
    justify-content: center;
    width: 16px;
    height: 16px;
    border: 1.5px solid var(--muted);
    border-radius: var(--radius-small);
}

[aria-checked='true'] .check {
    background: var(--accent);
    border-color: var(--accent);
    color: #132c40;
}

.check svg {
    width: 13px;
    height: 13px;
    stroke-width: 3;
}

.details svg {
    color: var(--muted);
    width: 16px;
    height: 16px;
}

.details span,
.details strong {
    margin-left: auto;
    font-size: 12px;
    font-weight: 500;
}

.details span {
    min-width: 62px;
    text-align: center;
    padding: 2px 6px;
    background: var(--fill);
    border-radius: var(--radius-small);
}

.unavailable {
    opacity: 0.55;
}

.action {
    display: grid;
    place-items: center;
}

.action button {
    padding: 9px 8px;
    gap: 10px;
    flex-direction: column;
    font-size: 12px;
}

.record-dot {
    width: 48px;
    height: 48px;
    border: 4px solid white;
    background: radial-gradient(circle, #ff4657 47%, #fff 50%);
    clip-path: circle(50%);
}

.action button:enabled:hover .record-dot {
    background: radial-gradient(circle, #ff3547 56%, #fff 59%);
}

footer {
    padding: 8px 18px;
    font-size: 12px;
    line-height: 18px;
    border-top: 1px solid var(--border);
    color: var(--muted);
}

footer p:not(.notice) {
    font-size: 11px;
}

@media (max-width: 495px) {
    .controls {
        grid-template-columns: 1fr;
        padding: 8px;
    }

    .switches,
    .details {
        border: 0;
        padding: 0;
        grid-auto-rows: 30px;
    }

    .modes button {
        padding: 0 6px;
    }

    .modes svg {
        display: none;
    }

    .action button {
        flex-direction: row;
    }

    .record-dot {
        width: 32px;
        height: 32px;
    }
}
</style>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, shallowRef, useTemplateRef, watch } from 'vue'
import {
    AppWindow,
    Check,
    ChevronDown,
    Clock3,
    Gauge,
    GripVertical,
    Image,
    Monitor,
    RefreshCw,
    Scan,
    ShieldCheck,
    Timer,
    X,
} from 'lucide-vue-next'
import { currentWindow } from 'mygo-runtime'

import { desktopApi, events } from '../bridge'
import { errorMessage, formatDimensions } from '../format'
import DurationSelect from '../preferences/duration-select.vue'
import SettingSelect from '../preferences/setting-select.vue'
import { COUNTDOWN_OPTIONS, FRAME_RATE_OPTIONS, RESOLUTION_HINTS, RESOLUTION_OPTIONS } from '../recording-options'
import SelectionOverlay from './selection-overlay.vue'
import { useCaptureOptions } from './use-capture-options'
import WindowList from './window-list.vue'

import type { Catalog, RecordingSettings, Region, Source } from '../bridge'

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
const defaults = shallowRef<RecordingSettings>()
const settings = ref<RecordingSettings>()
const countdown = ref(0)
const cancelling = ref(false)
const issue = ref('')
const position = ref<PanelPosition>()
let offset: Pick<Region, 'x' | 'y'> | undefined
let unsubscribe: (() => void) | undefined

const { options, switches } = useCaptureOptions(catalog)
const screen = computed(() => catalog.value?.displays?.find((item) => item.id === displayId.value))
const selected = computed(() => catalog.value?.windows?.find((item) => item.id === windowId.value))
const target = computed(() => (mode.value === 'window' ? selected.value : screen.value))
const exceedsLimit = computed(() => {
    // 缺少来源或选区时尚不能判断，保持开始按钮禁用。
    const source = target.value
    const bounds = mode.value === 'region' ? region.value : source
    if (!source || !bounds || !settings.value || !catalog.value) return

    // 其他档位由原生端限制在 2560 × 1440 以内。只有原画需要按偶数像素校验平台上限。
    if (settings.value.resolution !== 'original') return false
    const width = Math.ceil((bounds.width * source.scale) / 2) * 2
    const height = Math.ceil((bounds.height * source.scale) / 2) * 2
    return Math.max(width, height) > catalog.value.maxEdge || width * height > catalog.value.maxPixels
})
const modified = computed(() => {
    const saved = defaults.value
    const current = settings.value
    if (!saved || !current) return false
    return (
        current.durationSeconds !== saved.durationSeconds ||
        current.countdownSeconds !== saved.countdownSeconds ||
        current.frameRate !== saved.frameRate ||
        current.resolution !== saved.resolution
    )
})
const canStart = computed(() => {
    if (loading.value || pending.value || dragging.value || !catalog.value?.granted) return false
    return exceedsLimit.value === false
})

/** 读取可用来源，只在首次打开时应用默认录制方式。 */
async function refresh(requestAccess = false) {
    // 只在用户主动授权时调用系统权限入口。
    if (loading.value || pending.value) return
    loading.value = true
    issue.value = ''
    try {
        // 仅复制本次可调整的参数，刷新来源和重新授权都保留当前模式。
        if (!settings.value) {
            const { recording, initialMode } = await desktopApi.preferences()
            mode.value = MODES.find((item) => item.id === initialMode)?.id ?? 'display'
            defaults.value = recording
            settings.value = {
                durationSeconds: recording.durationSeconds,
                countdownSeconds: recording.countdownSeconds,
                frameRate: recording.frameRate,
                resolution: recording.resolution,
            }
        }
        if (requestAccess) await desktopApi.requestAccess()
        const next = await desktopApi.sources()
        catalog.value = next
        displayId.value = next.displayId
        // 窗口引用每次枚举都会改变。同屏刷新时优先保留用户刚调整的选区。
        windowId.value = ''
        if (screen.value) {
            region.value ??= screen.value.lastRegion ?? undefined
        } else {
            region.value = undefined
            if (next.granted) issue.value = '未找到当前显示器，请重新打开录制面板。'
        }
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
        region.value = screen.value?.lastRegion ?? undefined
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
    if (!canStart.value || !target.value || !settings.value) return
    pending.value = true
    issue.value = ''
    try {
        await desktopApi.start({
            mode: mode.value,
            sourceId: target.value.id,
            region: mode.value === 'region' && region.value ? region.value : EMPTY_REGION,
            settings: { ...settings.value },
            ...options.value,
        })
    } catch (error) {
        issue.value = errorMessage(error)
    } finally {
        // 取消倒计时或启动前校验失败时，继续使用原来的选择。
        countdown.value = 0
        cancelling.value = false
        pending.value = false
    }
}

/** 让宿主撤销待启动请求，等待原来的开始调用结束后恢复面板。 */
async function cancelCountdown() {
    // 快速重复点击和按 Esc 只提交一次取消。
    if (cancelling.value) return
    cancelling.value = true
    try {
        await desktopApi.cancelCountdown()
    } catch (error) {
        cancelling.value = false
        issue.value = errorMessage(error)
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
    // 倒计时引起的临时缩放保留拖动位置，更换显示器才需要重新居中。
    if (pending.value) return
    offset = undefined
    position.value = undefined
}

/** Esc 优先取消倒计时，普通预选时关闭面板。 */
function cancel(event: KeyboardEvent) {
    // 避免系统面板和页面同时响应一次 Esc。
    if (event.key !== 'Escape' || event.defaultPrevented || event.repeat) return
    event.preventDefault()
    if (countdown.value) void cancelCountdown()
    else void currentWindow.close()
}

watch(windowId, (value) => {
    if (value) choosingWindow.value = false
})
onMounted(() => {
    unsubscribe = events.countdownChanged.on((seconds) => {
        if (pending.value) countdown.value = seconds
    })
    window.addEventListener('keydown', cancel)
    window.addEventListener('resize', resetPosition)
    void refresh()
})
onUnmounted(() => {
    unsubscribe?.()
    window.removeEventListener('keydown', cancel)
    window.removeEventListener('resize', resetPosition)
})
</script>

<template>
    <div
        v-if="countdown"
        class="countdown"
    >
        <span>即将开始录制</span>
        <strong
            aria-live="polite"
            aria-atomic="true"
        >
            {{ countdown }}
        </strong>
        <button
            :disabled="cancelling"
            title="取消倒计时 (Esc)"
            @click="cancelCountdown"
        >
            取消
            <kbd>Esc</kbd>
        </button>
    </div>
    <SelectionOverlay
        v-else-if="catalog?.granted && screen && !loading"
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
        v-if="!countdown"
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
            v-else-if="!catalog || !catalog.granted || !screen || !settings"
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
            <p
                v-if="issue || exceedsLimit"
                role="alert"
                class="notice"
            >
                {{ issue || '当前范围无法使用原画，请改选超清或缩小录制范围。' }}
            </p>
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
                        :title="item.unavailable || item.hint || item.label"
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
                    <SettingSelect
                        v-model="settings.resolution"
                        label="录制画质"
                        :title="RESOLUTION_HINTS[settings.resolution]"
                        :options="RESOLUTION_OPTIONS"
                        :disabled="pending"
                        compact
                    >
                        <Image />
                        画质
                    </SettingSelect>
                    <SettingSelect
                        :model-value="String(settings.frameRate)"
                        label="录制帧率"
                        title="录制帧率上限，静止画面实际帧率可能更低"
                        :options="FRAME_RATE_OPTIONS"
                        :disabled="pending"
                        compact
                        @update:model-value="settings.frameRate = Number($event)"
                    >
                        <Gauge />
                        帧率
                    </SettingSelect>
                    <DurationSelect
                        v-model="settings.durationSeconds"
                        :disabled="pending"
                        compact
                    >
                        <Clock3 />
                        定时录制
                    </DurationSelect>
                    <SettingSelect
                        :model-value="String(settings.countdownSeconds)"
                        label="录制倒计时"
                        title="开始前预留准备时间"
                        :options="COUNTDOWN_OPTIONS"
                        :disabled="pending"
                        compact
                        @update:model-value="settings.countdownSeconds = Number($event)"
                    >
                        <Timer />
                        倒计时
                    </SettingSelect>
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
                    <small v-if="modified">仅对本次录制生效</small>
                </div>
            </div>
        </template>
    </section>
</template>

<style scoped>
.countdown {
    position: fixed;
    inset: 0;
    margin: auto;
    width: min(156px, 100vw);
    height: min(148px, 100vh);
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 5px;
    padding: 10px;
    color: var(--muted);
    background: rgb(28 31 38 / 95%);
    border: 1px solid rgb(255 255 255 / 24%);
    border-radius: var(--radius-large);
    font-size: 13px;
}

.countdown strong {
    color: var(--text);
    font-size: 58px;
    line-height: 1.12;
    font-weight: 600;
}

.countdown button {
    padding: 5px 11px;
    color: var(--text);
    background: var(--fill);
    font-weight: 450;
}

.countdown kbd {
    color: var(--muted);
    font: inherit;
    font-size: 11px;
}

.backdrop {
    position: fixed;
    inset: 0;
    background: rgb(4 11 23 / 20%);
}

.panel {
    --panel-bottom: clamp(16px, 16vh, 168px);
    --panel-content-height: 208px;
    position: fixed;
    left: 50%;
    bottom: var(--panel-bottom);
    transform: translateX(-50%);
    width: min(564px, calc(100vw - 16px));
    max-height: calc(100vh - var(--panel-bottom) - 16px);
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

.source:has(select):hover,
.source:has(select:focus-visible) {
    background: var(--fill);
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
    min-height: var(--panel-content-height);
    gap: 9px;
}

.message > svg {
    width: 27px;
    height: 27px;
    color: var(--accent);
}

.notice {
    margin: 10px 18px 0;
    font-size: 12px;
}

.controls {
    display: grid;
    grid-template-columns: 1fr 1.1fr 108px;
    padding: 12px 0;
    min-height: var(--panel-content-height);
}

.switches,
.details {
    display: grid;
    align-items: stretch;
    padding-inline: 10px;
    border-right: 1px solid var(--border);
}

.switches button {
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

.details {
    grid-auto-rows: 1fr;
}

.action {
    display: flex;
    align-items: center;
    justify-content: center;
    flex-direction: column;
}

.action small {
    color: var(--accent);
    font-size: 11px;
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

@media (max-width: 540px) {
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

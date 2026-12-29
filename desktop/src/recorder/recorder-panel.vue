<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import {
    AppWindow,
    Check,
    Circle,
    Film,
    Keyboard,
    KeyboardOff,
    Mic,
    MicOff,
    MousePointer2,
    MousePointer2Off,
    RefreshCw,
    Search,
    ShieldCheck,
    Square,
    Volume2,
    VolumeOff,
} from 'lucide-vue-next'

import { desktopApi } from '../bridge'
import { errorMessage, formatSize, formatTime } from '../format'

import type { Catalog, RecordingSnapshot, StartOptions } from '../bridge'

type RecordingSwitch = Exclude<keyof StartOptions, 'sourceId'>

const props = defineProps<{
    view: RecordingSnapshot
    pending: boolean
    issue: string
}>()
const emit = defineEmits<{
    start: [options: StartOptions]
    stop: []
    edit: []
}>()

const appName = document.title
const catalog = shallowRef<Catalog>()
const loading = ref(false)
const sourceId = ref('')
const query = ref('')
const sourceError = ref('')
const shouldHideCursor = useRecordingSwitch('hideCursor', false)
const isKeyDisplayEnabled = useRecordingSwitch('showKeys', false)
const isSystemAudioEnabled = useRecordingSwitch('systemAudio', true)
const isMicrophoneEnabled = useRecordingSwitch('microphone', false)

const isCursorEnabled = computed(() => !catalog.value?.canHideCursor || !shouldHideCursor.value)
const active = computed(() => props.view.state !== 'idle')
const status = computed(() => {
    if (props.view.state === 'starting') return '正在等待首帧'
    if (props.view.state === 'finishing') return '正在保存原片'
    return '正在录制'
})
const sources = computed(() => {
    const keyword = query.value.trim().toLowerCase()
    return catalog.value?.windows.filter((item) => item.name.toLowerCase().includes(keyword)) ?? []
})
const selected = computed(() => sources.value.find((item) => item.id === sourceId.value))
const problem = computed(() => sourceError.value || props.issue || props.view.message || props.view.warning)
const audioSummary = computed(() => {
    // 重载后以宿主已经确认的录制选项为准。
    const { systemAudio, microphone } = props.view.options
    if (systemAudio && microphone) return '系统声音 + 麦克风'
    if (systemAudio) return '系统声音'
    return microphone ? '麦克风' : '仅画面'
})

/** 恢复录制开关，并在用户切换时保存到本机。 */
function useRecordingSwitch(name: RecordingSwitch, defaultValue: boolean) {
    // 没有本地偏好时沿用上次录制的选择，首次打开才使用默认值。
    const key = `screen-cut:recording:${name}`
    const isEnabled = ref(props.view.sessionId ? props.view.options[name] : defaultValue)
    try {
        const saved = localStorage.getItem(key)
        if (saved === 'true' || saved === 'false') isEnabled.value = saved === 'true'
    } catch {
        // 本地存储不可用时仍允许录制。
    }

    // 只保存用户改过的开关，避免平台能力限制覆盖偏好。
    watch(isEnabled, (value) => {
        try {
            localStorage.setItem(key, String(value))
        } catch {
            // 写入失败不影响本次选择。
        }
    })
    return isEnabled
}

/** 将本次录屏的画面选项和平台支持的音源交给宿主。 */
function startRecording() {
    // 不支持隐藏鼠标或采集声音时，只调整本次提交给宿主的选项。
    const supportsAudio = catalog.value?.supportsAudio === true
    emit('start', {
        sourceId: sourceId.value,
        hideCursor: !isCursorEnabled.value,
        showKeys: isKeyDisplayEnabled.value,
        systemAudio: supportsAudio && isSystemAudioEnabled.value,
        microphone: supportsAudio && isMicrophoneEnabled.value,
    })
}

/** 更新窗口列表，每次枚举后都要求用户重新选择有效引用。 */
async function refresh(requestAccess = false) {
    // 首次进入只查询权限，点击授权后才请求系统弹窗。
    if (loading.value || active.value) return
    loading.value = true
    sourceId.value = ''
    sourceError.value = ''
    try {
        if (requestAccess) await desktopApi.requestAccess()
        catalog.value = await desktopApi.sources()
    } catch (error) {
        catalog.value = undefined
        sourceError.value = errorMessage(error)
    } finally {
        loading.value = false
    }
}

watch(active, (value) => {
    // 启动失败或用户提前取消后，重新核对窗口列表。
    if (!value) void refresh()
})
onMounted(() => refresh())
</script>

<template>
    <header class="between">
        <h1>{{ active ? status : '选择录制窗口' }}</h1>
        <button
            v-if="view.original && !active"
            class="button"
            @click="emit('edit')"
        >
            <Film />
            上次录屏
        </button>
        <span
            v-else
            class="row muted"
        >
            <template v-if="active">
                {{ audioSummary }} · {{ view.options.hideCursor ? '隐藏鼠标' : '录制鼠标' }} ·
                <template v-if="view.options.showKeys">显示按键 · </template>
            </template>
            <template v-else-if="catalog && !catalog.supportsAudio">仅画面 · </template>
            MP4 · 30 fps 上限
        </span>
    </header>

    <section
        v-if="active"
        class="empty session"
    >
        <div
            :class="{ spinning: view.state !== 'finishing' }"
            class="signal"
        ></div>
        <strong class="timer">{{ formatTime(view.elapsedUs) }}</strong>
        <p class="truncate">{{ view.source }}</p>
        <p class="muted">{{ formatSize(view.bytes) }} · 已写入 {{ view.frames }} 帧 · 丢帧 {{ view.dropped }}</p>
        <button
            :disabled="pending || view.state === 'finishing'"
            class="button record"
            @click="emit('stop')"
        >
            <Square fill="currentColor" />
            {{ view.state === 'finishing' ? '正在收尾…' : '停止并保存' }}
        </button>
    </section>

    <template v-else>
        <div class="row">
            <label class="row search">
                <Search />
                <input
                    v-model="query"
                    type="search"
                    placeholder="搜索应用或窗口标题"
                    aria-label="搜索应用或窗口标题"
                />
            </label>
            <button
                :disabled="loading || pending"
                class="button"
                @click="refresh()"
            >
                <RefreshCw :class="{ spinning: loading }" />
                刷新
            </button>
        </div>
        <section class="catalog">
            <div
                v-if="loading"
                class="empty muted"
            >
                正在读取窗口…
            </div>
            <div
                v-else-if="catalog && !catalog.granted"
                class="empty"
            >
                <ShieldCheck />
                <h2>允许 {{ appName }} 录制屏幕</h2>
                <p class="muted">在系统设置中允许屏幕录制，按提示重新打开应用后刷新列表。</p>
                <button
                    class="button primary"
                    @click="refresh(true)"
                >
                    授权录屏
                </button>
            </div>
            <div
                v-else-if="!sources.length"
                class="empty muted"
            >
                {{ query ? '没有匹配的窗口，请调整搜索内容。' : '暂无可录制的窗口，请打开目标窗口后刷新。' }}
            </div>
            <div
                v-else
                aria-label="可录制窗口"
                class="list"
            >
                <button
                    v-for="source in sources"
                    :key="source.id"
                    :title="source.name"
                    :aria-pressed="source.id === sourceId"
                    :disabled="pending"
                    class="window"
                    @click="sourceId = source.id"
                >
                    <AppWindow />
                    <span class="truncate">{{ source.name }}</span>
                    <small>{{ source.width }} × {{ source.height }}</small>
                    <Check v-if="source.id === sourceId" />
                </button>
            </div>
        </section>
        <div
            v-if="catalog?.granted"
            class="row options"
        >
            <button
                role="switch"
                aria-label="录制鼠标"
                :aria-checked="isCursorEnabled"
                :disabled="loading || pending || !catalog.canHideCursor"
                title="仅影响视频中的鼠标指针"
                class="button"
                @click="shouldHideCursor = !shouldHideCursor"
            >
                <MousePointer2 v-if="isCursorEnabled" />
                <MousePointer2Off v-else />
                录制鼠标 · {{ isCursorEnabled ? '开' : '关' }}
            </button>
            <button
                role="switch"
                aria-label="显示按键"
                :aria-checked="isKeyDisplayEnabled"
                :aria-describedby="isKeyDisplayEnabled ? 'keys-notice' : undefined"
                :disabled="loading || pending"
                class="button"
                @click="isKeyDisplayEnabled = !isKeyDisplayEnabled"
            >
                <Keyboard v-if="isKeyDisplayEnabled" />
                <KeyboardOff v-else />
                显示按键 · {{ isKeyDisplayEnabled ? '开' : '关' }}
            </button>
            <button
                v-if="catalog.supportsAudio"
                role="switch"
                aria-label="系统声音"
                :aria-checked="isSystemAudioEnabled"
                :disabled="loading || pending"
                class="button"
                @click="isSystemAudioEnabled = !isSystemAudioEnabled"
            >
                <Volume2 v-if="isSystemAudioEnabled" />
                <VolumeOff v-else />
                系统声音 · {{ isSystemAudioEnabled ? '开' : '关' }}
            </button>
            <button
                v-if="catalog.supportsAudio"
                role="switch"
                aria-label="麦克风"
                :aria-checked="isMicrophoneEnabled"
                :disabled="loading || pending"
                class="button"
                @click="isMicrophoneEnabled = !isMicrophoneEnabled"
            >
                <Mic v-if="isMicrophoneEnabled" />
                <MicOff v-else />
                麦克风 · {{ isMicrophoneEnabled ? '开' : '关' }}
            </button>
            <div class="hints">
                <small v-if="!catalog.canHideCursor">当前系统不支持隐藏鼠标指针。</small>
                <small v-if="catalog.supportsAudio && isSystemAudioEnabled">
                    会录入其他应用的声音。{{ isMicrophoneEnabled ? '建议戴耳机，减少回声。' : '' }}
                </small>
                <small v-else-if="catalog.supportsAudio">
                    {{ isMicrophoneEnabled ? '只录制默认麦克风的声音。' : '仅录制画面。' }}
                </small>
                <small
                    v-if="isKeyDisplayEnabled"
                    id="keys-notice"
                    role="status"
                >
                    在目标窗口按下的键会显示在原片中，请注意密码等敏感信息。
                </small>
            </div>
        </div>
        <footer class="between">
            <div class="summary">
                <strong class="truncate">{{ selected?.name || '请选择一个窗口' }}</strong>
                <p class="muted">可用其他窗口遮挡目标。最小化或暂停绘制可能导致画面停顿。</p>
            </div>
            <button
                :disabled="!selected || loading || pending"
                class="button record"
                @click="startRecording"
            >
                <Circle fill="currentColor" />
                开始录制
            </button>
        </footer>
    </template>
    <p
        v-if="problem"
        role="alert"
        class="notice"
    >
        {{ problem }}
    </p>
</template>

<style scoped>
.search,
.catalog,
.session {
    border: 1px solid var(--border);
    background: var(--surface);
    border-radius: var(--radius-large);
}

.search {
    flex: 1;
    color: var(--muted);
    padding-inline: 12px;
    height: 36px;
}

.search:focus-within {
    border-color: var(--accent);
}

input {
    flex: 1;
    appearance: none;
    border: 0;
    outline: 0;
    color: var(--text);
    background: transparent;
}

.catalog {
    flex: 1;
    min-height: 130px;
    display: flex;
    padding: 5px;
}

.list {
    flex: 1;
    min-width: 0;
    overflow: auto;
}

.window {
    display: grid;
    grid-template-columns: 28px 1fr auto 18px;
    text-align: left;
    width: 100%;
    padding: 14px;
    gap: 12px;
}

.window svg:first-child,
.empty > svg {
    width: 24px;
    height: 24px;
    color: var(--accent);
}

.window[aria-pressed='true'],
.options button[aria-checked='true'] {
    background: var(--tint);
    color: var(--accent);
}

.options button[aria-checked='true'] {
    border-color: var(--accent);
}

.options {
    flex-wrap: wrap;
    row-gap: 6px;
}

.hints {
    display: grid;
    flex-basis: 100%;
}

.hints:empty {
    display: none;
}

.summary {
    min-width: 0;
    display: grid;
    gap: 3px;
}

.record {
    min-width: 144px;
    min-height: 42px;
    font-size: 15px;
}

.record svg {
    width: 14px;
    height: 14px;
}

.session {
    min-width: 0;
    padding: 24px;
}

.session .truncate {
    max-width: 100%;
}

.session button {
    margin-top: 18px;
}

.timer {
    font-size: 64px;
    line-height: 1.1;
    font-weight: 550;
    letter-spacing: -2px;
}

.signal {
    width: 34px;
    height: 34px;
    background: conic-gradient(#de354b 75%, transparent 75%);
    mask: radial-gradient(transparent 52%, black 55% 67%, transparent 70%);
}

.spinning {
    animation: spin 1.8s linear infinite;
}

@keyframes spin {
    to {
        transform: rotate(360deg);
    }
}
</style>

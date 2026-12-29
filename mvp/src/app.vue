<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
    AppWindow,
    Check,
    ChevronDown,
    CircleAlert,
    Crop,
    Focus,
    FolderOpen,
    Layers,
    Monitor,
    Play,
    RefreshCw,
    Scan,
    ShieldCheck,
    Square,
    VolumeOff,
} from 'lucide-vue-next'

import { Recorder } from './mygo'

import type { Catalog, Region, Report } from './mygo'

const MODES = [
    {
        value: 'display',
        title: '全屏',
        icon: Monitor,
    },
    {
        value: 'region',
        title: '选定区域',
        icon: Scan,
    },
    {
        value: 'window',
        title: '指定窗口',
        icon: AppWindow,
    },
] as const
const CODECS = [
    {
        value: 'h264',
        title: 'H.264',
    },
    {
        value: 'hevc',
        title: 'HEVC',
    },
] as const
const EMPTY_REGION: Region = {
    x: 0,
    y: 0,
    width: 0,
    height: 0,
}

const mode = ref<(typeof MODES)[number]['value']>('window')
const catalog = ref<Catalog>()
const displayId = ref(0)
const windowId = ref(0)
const region = ref(EMPTY_REGION)
const codec = ref('hevc')
const frameRate = ref(30)
const report = ref<Report>()
const errorMessage = ref('')
const busy = ref(false)
const isDemo = ref(false)
let pollTimer: number | undefined

const isRecording = computed(() => report.value?.active === true)
const isLocked = computed(() => busy.value || isRecording.value)
const isWindow = computed(() => mode.value === 'window')
const sources = computed(() => (isWindow.value ? catalog.value?.windows : catalog.value?.displays) ?? [])
const sourceId = computed({
    get: () => (isWindow.value ? windowId.value : displayId.value),
    set: (id: number) => {
        // 框选坐标只对选区所在的显示器有效。
        if (isWindow.value) {
            windowId.value = id
        } else {
            displayId.value = id
            region.value = EMPTY_REGION
        }
    },
})
const needsRegion = computed(() => mode.value === 'region' && !region.value.width)
const canRecord = computed(() => !!sourceId.value && !needsRegion.value && !!catalog.value?.granted)
const hint = computed(() => {
    // 先提示下一步可以执行的操作，再描述录制范围。
    if (!catalog.value?.granted) return '首次录屏需要系统授权。授权后请重新打开应用。'
    if (isWindow.value) return '只录目标窗口，可被遮挡。最小化或应用暂停绘制时画面可能停顿。'
    if (mode.value === 'display') return '录制整块显示器，自动排除 Screen Cut 控制窗口。'
    if (needsRegion.value) return '拖动鼠标框选范围，按 Esc 取消。'
    return '已选区域 ' + region.value.width + ' × ' + region.value.height + ' 点，录制区域内可见的画面。'
})
const elapsed = computed(() => {
    // 使用录屏的实际媒体时间，分钟数可超过 59。
    const seconds = Math.floor(report.value?.seconds ?? 0)
    return String(Math.floor(seconds / 60)).padStart(2, '0') + ':' + String(seconds % 60).padStart(2, '0')
})
const size = computed(() => {
    // 与访达一致，按十进制单位展示。
    const bytes = report.value?.bytes ?? 0
    return bytes < 1_000_000 ? Math.round(bytes / 1000) + ' KB' : (bytes / 1_000_000).toFixed(2) + ' MB'
})

/** 串行处理用户操作，在界面中显示平台给出的错误。 */
async function perform(action: () => Promise<void>) {
    // 双击启动或停止不会创建多个录制任务。
    if (busy.value) return
    busy.value = true
    errorMessage.value = ''
    try {
        await action()
    } catch (error) {
        errorMessage.value = error instanceof Error ? error.message : String(error)
    } finally {
        busy.value = false
    }
}

/** 刷新目标列表，已失效的窗口必须由用户重新选择。 */
async function refresh() {
    // 显示器移除后清空旧选区，避免意外录制其他画面。
    const next = await Recorder.sources()
    if (!next.displays.some((item) => item.id === displayId.value)) {
        displayId.value = next.displays[0]?.id ?? 0
        region.value = EMPTY_REGION
    }
    if (!next.windows.some((item) => item.id === windowId.value)) {
        windowId.value = 0
    }
    catalog.value = next
}

/** 用户主动请求系统录屏权限。 */
async function authorize() {
    // 系统设置已经生效时直接刷新可录制窗口。
    await Recorder.requestAccess()
    await refresh()
}

/** 打开原生框选器，取消时保留原选区。 */
async function pickRegion() {
    // 底层使用显示器内的逻辑点坐标。
    const selected = await Recorder.pickRegion(displayId.value)
    if (selected.width) region.value = selected
}

/** 更新录屏统计，停止后不再请求原生模块。 */
function displayReport(next: Report) {
    // 中断时仍展示成功保存的成品。
    window.clearTimeout(pollTimer)
    report.value = next
    errorMessage.value = next.warning
    if (next.active) pollTimer = window.setTimeout(poll, 500)
}

/** 串行获取进度，忽略停止操作之前的过期响应。 */
async function poll() {
    // 封装中的进度请求不覆盖最终文件状态。
    const current = report.value
    try {
        const next = await Recorder.status()
        if (report.value === current) displayReport(next)
    } catch (error) {
        errorMessage.value = String(error)
        if (isRecording.value) pollTimer = window.setTimeout(poll, 1000)
    }
}

/** 启动用户指定的录屏或仅针对内置样本的遮挡自测。 */
async function start(demo = false) {
    // 自测无法使用用户选择的窗口或区域。
    const result = await Recorder.start({
        mode: demo ? 'demo' : mode.value,
        sourceId: demo ? 0 : sourceId.value,
        region: demo ? EMPTY_REGION : region.value,
        codec: codec.value,
        frameRate: frameRate.value,
    })
    isDemo.value = demo
    displayReport(result)
}

/** 结束录制，即使封装失败也要回到可再次录制的状态。 */
async function stop() {
    // 以写入器完成收尾后的状态为准。
    window.clearTimeout(pollTimer)
    try {
        displayReport(await Recorder.stop())
    } catch (error) {
        displayReport(await Recorder.status())
        throw error
    }
}

onMounted(() => {
    // 刷新页面时恢复会话。命令行自测只能录制当前进程的样本。
    void perform(async () => {
        const params = new URLSearchParams(location.search)
        displayReport(await Recorder.status())
        if (!isRecording.value && params.has('self-test')) {
            if (params.has('h264')) codec.value = 'h264'
            if (params.has('60fps')) frameRate.value = 60
            await start(true)
        }
        await refresh()
        if (params.has('request-access') && !catalog.value?.granted) await authorize()
    })
})

onUnmounted(() => {
    // 录制生命周期由宿主负责，页面退出只清理轮询。
    window.clearTimeout(pollTimer)
})
</script>

<template>
    <header>
        <Focus :size="18" />
        Screen Cut
    </header>
    <main>
        <section>
            <div class="row heading">
                <h1>录制范围</h1>
                <button
                    :disabled="isLocked || !catalog"
                    title="用内置窗口录制 12 秒，验证被完全遮挡时的画面"
                    class="link demo"
                    @click="perform(() => start(true))"
                >
                    <Layers :size="16" />
                    遮挡自测
                    <span>12s</span>
                </button>
            </div>
            <div class="modes">
                <button
                    v-for="item in MODES"
                    :key="item.value"
                    :aria-pressed="mode === item.value"
                    :disabled="isLocked"
                    class="mode"
                    @click="mode = item.value"
                >
                    <component
                        :is="item.icon"
                        :size="25"
                    />
                    {{ item.title }}
                    <Check
                        v-if="mode === item.value"
                        :size="15"
                        class="check"
                    />
                </button>
            </div>
            <div class="row source">
                <label>
                    <select
                        v-model="sourceId"
                        :aria-label="isWindow ? '目标窗口' : '显示器'"
                        :disabled="isLocked || !sources.length"
                    >
                        <option
                            :value="0"
                            disabled
                        >
                            {{ isWindow ? '选择要录制的窗口' : '选择显示器' }}
                        </option>
                        <option
                            v-for="item in sources"
                            :key="item.id"
                            :value="item.id"
                        >
                            {{ item.name }}　{{ Math.round(item.width * item.scale) }} × {{ Math.round(item.height * item.scale) }}
                        </option>
                    </select>
                    <ChevronDown :size="16" />
                </label>
                <button
                    v-if="mode === 'region'"
                    :disabled="isLocked || !displayId"
                    class="outline"
                    @click="perform(pickRegion)"
                >
                    <Crop :size="16" />
                    {{ needsRegion ? '框选区域' : '重新框选' }}
                </button>
                <button
                    :disabled="isLocked"
                    title="刷新录制来源"
                    aria-label="刷新录制来源"
                    class="outline icon"
                    @click="perform(refresh)"
                >
                    <RefreshCw :size="15" />
                </button>
            </div>
            <p class="hint">
                <ShieldCheck :size="15" />
                {{ hint }}
            </p>
        </section>
        <section class="settings">
            <div class="row">
                <strong>视频编码</strong>
                <div class="segmented">
                    <button
                        v-for="item in CODECS"
                        :key="item.value"
                        :aria-pressed="codec === item.value"
                        :disabled="isLocked"
                        @click="codec = item.value"
                    >
                        {{ item.title }}
                    </button>
                </div>
            </div>
            <div class="row">
                <strong>帧率上限</strong>
                <div class="segmented">
                    <button
                        v-for="fps in [30, 60]"
                        :key="fps"
                        :aria-pressed="frameRate === fps"
                        :disabled="isLocked"
                        @click="frameRate = fps"
                    >
                        {{ fps }} fps
                    </button>
                </div>
            </div>
        </section>
        <p
            v-if="errorMessage"
            role="alert"
            class="error"
        >
            <CircleAlert :size="16" />
            {{ errorMessage }}
        </p>
        <div
            v-if="report?.file"
            class="row report"
        >
            <div>
                <strong>{{ isRecording ? (isDemo ? '遮挡自测中' : '录制中') : '已保存' }}</strong>
                <b>{{ elapsed }}</b>
                <b>{{ size }}</b>
                <p>
                    {{ report.width }} × {{ report.height }} · 采集 {{ report.frames }} 帧 · 编码丢帧 {{ report.dropped }}
                </p>
            </div>
            <div
                v-if="!isRecording"
                class="actions"
            >
                <button
                    class="link"
                    @click="perform(() => Recorder.openRecording(false))"
                >
                    <Play :size="15" />
                    播放
                </button>
                <button
                    :title="report.file"
                    aria-label="在访达中显示"
                    class="link"
                    @click="perform(() => Recorder.openRecording(true))"
                >
                    <FolderOpen :size="17" />
                    访达
                </button>
            </div>
        </div>
        <footer>
            <div>
                <strong>
                    <FolderOpen :size="16" />
                    影片 / Screen Cut
                </strong>
                <p>
                    <VolumeOff :size="14" />
                    MP4 · 仅录制画面
                </p>
            </div>
            <button
                v-if="isRecording"
                :disabled="busy"
                class="primary stop"
                @click="perform(stop)"
            >
                <Square
                    :size="14"
                    fill="currentColor"
                />
                {{ busy ? '正在保存…' : '停止并保存' }}
            </button>
            <button
                v-else-if="catalog && !catalog.granted"
                :disabled="busy"
                class="primary grant"
                @click="perform(authorize)"
            >
                <ShieldCheck :size="18" />
                允许屏幕录制
            </button>
            <button
                v-else
                :disabled="!canRecord || busy"
                class="primary"
                @click="perform(() => start())"
            >
                <span class="dot"></span>
                开始录制
            </button>
        </footer>
    </main>
</template>

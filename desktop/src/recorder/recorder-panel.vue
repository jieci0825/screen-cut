<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { AppWindow, Check, Circle, Film, RefreshCw, Search, ShieldCheck, Square, VolumeOff } from 'lucide-vue-next'

import { desktopApi } from '../bridge'
import { errorMessage, formatSize, formatTime } from '../format'

import type { Catalog, RecordingSnapshot } from '../bridge'

const props = defineProps<{
    view: RecordingSnapshot
    pending: boolean
    issue: string
}>()
const emit = defineEmits<{
    start: [sourceId: string]
    stop: []
    edit: []
}>()

const appName = document.title
const catalog = shallowRef<Catalog>()
const loading = ref(false)
const sourceId = ref('')
const query = ref('')
const sourceError = ref('')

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
            <VolumeOff />
            仅画面 · MP4 · 30 fps 上限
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
        <footer class="between">
            <div class="summary">
                <strong class="truncate">{{ selected?.name || '请选择一个窗口' }}</strong>
                <p class="muted">可用其他窗口遮挡目标。最小化或暂停绘制可能导致画面停顿。</p>
            </div>
            <button
                :disabled="!selected || loading || pending"
                class="button record"
                @click="emit('start', sourceId)"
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

.window[aria-pressed='true'] {
    background: var(--tint);
    color: var(--accent);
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

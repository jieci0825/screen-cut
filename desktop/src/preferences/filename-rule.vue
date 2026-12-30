<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { FileVideo } from 'lucide-vue-next'

import SettingSelect from './setting-select.vue'

import type { FileSettings } from '../bridge'

const props = defineProps<{
    files: FileSettings
    disabled: boolean
}>()
const emit = defineEmits<{
    change: [change: Partial<FileSettings>]
}>()

const DATE_FORMATS = {
    '-': 'YYYY-MM-DD',
    '.': 'YYYY.MM.DD',
    '': 'YYYYMMDD',
}
const TIME_FORMATS = {
    '.': 'HH.mm.ss',
    '-': 'HH-mm-ss',
    '': 'HHmmss',
}

// 使用打开窗口时的本地时间，便于比较不同格式的同一份录屏。
const now = new Date()
const date = [now.getFullYear(), now.getMonth() + 1, now.getDate()].map((part) => String(part).padStart(2, '0'))
const time = [now.getHours(), now.getMinutes(), now.getSeconds()].map((part) => String(part).padStart(2, '0'))
const pathSeparator = window.mygo?.platform === 'win32' ? '\\' : '/'
const draft = ref<string>()
const prefix = computed({
    get: () => draft.value ?? props.files.prefix,
    set: (value: string) => (draft.value = value),
})
const filename = computed(() => {
    // 空前缀不保留空格，日期文件夹独立于文件名中的分隔符。
    const { dateSeparator, timeSeparator, groupByDate } = props.files
    const parts = [prefix.value.trim(), date.join(dateSeparator), time.join(timeSeparator)]
    const folder = groupByDate ? date.join('-') + pathSeparator : ''
    return folder + parts.filter(Boolean).join(' ') + '.mp4'
})

/** 输入期间实时预览，确认或失焦时只保存一次完整的前缀。 */
function savePrefix() {
    // 清空草稿后跟随父组件的提交结果，保留用户主动清空前缀的选择。
    if (draft.value === undefined) return
    const value = draft.value.trim()
    draft.value = undefined
    if (value !== props.files.prefix) {
        emit('change', {
            prefix: value,
        })
    }
}

// 从设置窗口直接切换到其他应用时，输入框本身可能仍然持有焦点。
onMounted(() => window.addEventListener('blur', savePrefix))
onUnmounted(() => window.removeEventListener('blur', savePrefix))
</script>

<template>
    <div class="fields">
        <label>
            文件名前缀
            <input
                v-model="prefix"
                :disabled="disabled"
                maxlength="64"
                placeholder="可选"
                @blur="savePrefix"
                @keydown.enter="!$event.isComposing && savePrefix()"
            />
        </label>
        <div class="field">
            日期格式
            <SettingSelect
                :model-value="files.dateSeparator"
                label="日期格式"
                :options="DATE_FORMATS"
                :disabled="disabled"
                @update:model-value="emit('change', { dateSeparator: $event })"
            />
        </div>
        <div class="field">
            时间格式
            <SettingSelect
                :model-value="files.timeSeparator"
                label="时间格式"
                :options="TIME_FORMATS"
                :disabled="disabled"
                @update:model-value="emit('change', { timeSeparator: $event })"
            />
        </div>
    </div>
    <div class="example">
        <FileVideo />
        <small>预览</small>
        <span
            :title="filename"
            class="truncate"
        >
            {{ filename }}
        </span>
    </div>
</template>

<style scoped>
.fields {
    display: grid;
    grid-template-columns: 1.4fr 1fr 1fr;
    gap: 14px;
    padding-block: 14px;
}

label,
.field {
    display: grid;
    min-width: 0;
    gap: 6px;
    font-size: 13px;
    font-weight: 500;
}

input {
    width: 100%;
    min-width: 0;
    height: 30px;
    padding-inline: 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-base);
    color: inherit;
    background: var(--surface);
    font: inherit;
    font-weight: 400;
}

.example {
    display: flex;
    align-items: center;
    gap: 8px;
    padding-block: 11px;
    border-top: 1px solid var(--border);
    font-size: 13px;
}

svg {
    color: var(--accent);
}

small {
    flex: none;
}
</style>

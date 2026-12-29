<script setup lang="ts">
import { computed, ref } from 'vue'
import { FileVideo } from 'lucide-vue-next'

import SettingSelect from './setting-select.vue'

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

// 使用打开窗口时的本地时间，调整格式时只改变文件名的排版。
const now = new Date()
const date = [now.getFullYear(), now.getMonth() + 1, now.getDate()].map((part) => String(part).padStart(2, '0'))
const time = [now.getHours(), now.getMinutes(), now.getSeconds()].map((part) => String(part).padStart(2, '0'))
const prefix = ref('Screen Cut')
const dateSeparator = ref('-')
const timeSeparator = ref('.')
const filename = computed(() => {
    // 前缀留空时直接以日期开头。
    const parts = [prefix.value.trim(), date.join(dateSeparator.value), time.join(timeSeparator.value)]
    return parts.filter(Boolean).join(' ') + '.mp4'
})
</script>

<template>
    <div class="fields">
        <label>
            文件名前缀
            <input
                v-model="prefix"
                placeholder="可选"
            />
        </label>
        <div class="field">
            日期格式
            <SettingSelect
                v-model="dateSeparator"
                label="日期格式"
                :options="DATE_FORMATS"
            />
        </div>
        <div class="field">
            时间格式
            <SettingSelect
                v-model="timeSeparator"
                label="时间格式"
                :options="TIME_FORMATS"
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

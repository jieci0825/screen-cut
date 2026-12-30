<script setup lang="ts">
import { FolderOpen } from 'lucide-vue-next'

import SettingRow from './setting-row.vue'

defineProps<{
    directory: string
    canReset: boolean
    pending: boolean
}>()
defineEmits<{
    open: []
    change: [reset: boolean]
}>()
</script>

<template>
    <SettingRow
        :icon="FolderOpen"
        label="保存位置"
        :hint="directory"
    >
        <div class="row">
            <button
                :disabled="pending"
                class="button"
                @click="$emit('open')"
            >
                打开文件夹
            </button>
            <button
                v-if="canReset"
                :disabled="pending"
                class="button"
                @click="$emit('change', true)"
            >
                恢复默认
            </button>
            <button
                :disabled="pending"
                class="button"
                @click="$emit('change', false)"
            >
                更改目录
            </button>
        </div>
    </SettingRow>
</template>

<style scoped>
.button {
    min-height: 29px;
    padding-inline: 10px;
    font-size: 13px;
}
</style>

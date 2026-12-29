<script setup lang="ts">
import { nextTick, ref, useTemplateRef } from 'vue'
import { FolderOpen } from 'lucide-vue-next'

import SettingRow from './setting-row.vue'

const props = defineProps<{
    directory: string
    pending: boolean
}>()
defineEmits<{
    open: []
}>()

const location = ref(props.directory)
const draft = ref('')
const isEditing = ref(false)
const field = useTemplateRef<HTMLInputElement>('field')

/** 在当前行编辑路径，取消时保留上一次预览。 */
async function editLocation() {
    // 等待输入框挂载后选中路径，便于直接粘贴替换。
    draft.value = location.value
    isEditing.value = true
    await nextTick()
    field.value?.focus()
    field.value?.select()
}

/** 只更新预览路径，不把输入的路径交给宿主。 */
function previewLocation() {
    // 清空路径时恢复应用原有的录屏目录。
    location.value = draft.value.trim() || props.directory
    isEditing.value = false
}
</script>

<template>
    <SettingRow
        :icon="FolderOpen"
        :label="location === directory ? '保存位置' : '保存位置（预览）'"
        :hint="isEditing ? undefined : location"
    >
        <form
            v-if="isEditing"
            class="row"
            @submit.prevent="previewLocation"
            @keydown.esc="isEditing = false"
        >
            <input
                ref="field"
                v-model="draft"
                aria-label="保存目录"
                :placeholder="directory"
            />
            <button
                type="button"
                class="button"
                @click="isEditing = false"
            >
                取消
            </button>
            <button class="button primary">完成</button>
        </form>
        <div
            v-else
            class="row"
        >
            <button
                v-if="location === directory"
                :disabled="pending"
                class="button"
                @click="$emit('open')"
            >
                打开文件夹
            </button>
            <button
                v-else
                class="button"
                @click="location = directory"
            >
                恢复默认
            </button>
            <button
                class="button"
                @click="editLocation"
            >
                更改目录
            </button>
        </div>
    </SettingRow>
</template>

<style scoped>
.button,
input {
    min-height: 29px;
    padding-inline: 10px;
    font-size: 13px;
}

input {
    width: 270px;
    border: 1px solid var(--border);
    border-radius: var(--radius-base);
    background: var(--background);
}
</style>

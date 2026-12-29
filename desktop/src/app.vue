<script setup lang="ts">
import { computed, ref } from 'vue'

import EditorPanel from './editor/editor-panel.vue'
import RecorderPanel from './recorder/recorder-panel.vue'
import { useRecording } from './recorder/use-recording'

const { view, issue, pending, connect, control } = useRecording()
const showOriginal = ref(false)
const dismissedId = ref('')
const editing = computed(() => {
    // 只自动打开这次成功保存的原片，失败或取消时仍允许手动回到上次录屏。
    const current = view.value
    if (current?.state !== 'idle' || !current.original) return false
    return (
        showOriginal.value ||
        (current.original.sessionId === current.sessionId && current.original.projectId !== dismissedId.value)
    )
})

/** 返回窗口列表时保留原片入口。 */
function newRecording() {
    // 同一份原片仅首次提交时自动切换到编辑器。
    dismissedId.value = view.value?.original?.projectId ?? ''
    showOriginal.value = false
}
</script>

<template>
    <main>
        <EditorPanel
            v-if="editing && view?.original"
            :key="view.original.projectId"
            :original="view.original"
            :view="view"
            @back="newRecording"
        />
        <RecorderPanel
            v-else-if="view"
            :view="view"
            :pending="pending"
            :issue="issue"
            @start="control('start', $event)"
            @stop="control('stop')"
            @edit="showOriginal = true"
        />
        <section
            v-else
            class="empty"
        >
            <p>{{ issue || '正在连接录制服务…' }}</p>
            <button
                v-if="issue"
                class="button"
                @click="connect"
            >
                重新连接
            </button>
        </section>
    </main>
</template>

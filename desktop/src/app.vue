<script setup lang="ts">
import { currentWindow } from 'mygo-runtime'

import EditorPanel from './editor/editor-panel.vue'
import PreferencesPanel from './preferences-panel.vue'
import RecorderPanel from './recorder/recorder-panel.vue'
import { useRecording } from './recorder/use-recording'

const { view, issue, connect } = useRecording()
const page = new URLSearchParams(location.search).get('view')
const appName = import.meta.env.DEV ? 'Screen Cut Dev' : 'Screen Cut'

// 宿主只为用户打开的功能创建窗口，网页重载不会发起录制或自动剪辑。
if (page === 'preferences') {
    document.title = '偏好设置'
} else if (page === 'editor') {
    document.title = '剪辑录屏'
} else {
    document.title = appName
    document.documentElement.classList.add('recording-overlay')
}
</script>

<template>
    <main v-if="page === 'editor' || page === 'preferences'">
        <PreferencesPanel
            v-if="page === 'preferences' && view"
            :view="view"
        />
        <EditorPanel
            v-else-if="page === 'editor' && view?.original"
            :key="view.original.projectId"
            :original="view.original"
            :view="view"
            @back="currentWindow.close()"
        />
        <section
            v-else
            class="empty"
        >
            <p>{{ issue || (view ? '当前没有可剪辑的录屏' : '正在连接录制服务…') }}</p>
            <button
                v-if="issue"
                class="button"
                @click="connect"
            >
                重新连接
            </button>
        </section>
    </main>
    <RecorderPanel v-else />
</template>

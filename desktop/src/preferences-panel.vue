<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Film, FolderOpen, Scissors } from 'lucide-vue-next'

import { desktopApi } from './bridge'
import { errorMessage, formatTime } from './format'

import type { PreferenceView, RecordingSnapshot } from './bridge'

defineProps<{
    view: RecordingSnapshot
}>()

const settings = ref<PreferenceView>()
const pending = ref(false)
const issue = ref('')

/** 从宿主读取真实偏好，设置窗口本身不请求录屏权限。 */
async function loadPreferences() {
    // 在偏好返回前不允许修改，防止用默认值覆盖旧设置。
    issue.value = ''
    try {
        settings.value = await desktopApi.preferences()
    } catch (error) {
        issue.value = errorMessage(error)
    }
}

/** 每次点击只执行一个操作，设置保存成功后再切换开关。 */
async function perform(action: 'toggle' | 'directory' | 'edit') {
    // 目录和可剪辑的原片都由宿主解析，页面不传文件路径。
    if (!settings.value || pending.value) return
    pending.value = true
    issue.value = ''
    try {
        if (action === 'toggle') {
            const next = !settings.value.autoOpenEditor
            await desktopApi.setAutoOpenEditor(next)
            settings.value.autoOpenEditor = next
        } else if (action === 'directory') {
            await desktopApi.openDirectory()
        } else {
            await desktopApi.openEditor()
        }
    } catch (error) {
        issue.value = errorMessage(error)
    } finally {
        pending.value = false
    }
}

onMounted(loadPreferences)
</script>

<template>
    <template v-if="settings">
        <section>
            <h2>录制完成后</h2>
            <div class="group">
                <div class="setting">
                    <Scissors />
                    <div>
                        <strong>自动打开剪辑窗口</strong>
                        <small>关闭时仅保存原片，不弹出窗口。</small>
                    </div>
                    <button
                        role="switch"
                        aria-label="录制完成后自动打开剪辑窗口"
                        :aria-checked="settings.autoOpenEditor"
                        :disabled="pending"
                        class="toggle"
                        @click="perform('toggle')"
                    ></button>
                </div>
            </div>
        </section>

        <section>
            <h2>录屏文件</h2>
            <div class="group">
                <div class="setting">
                    <FolderOpen />
                    <div>
                        <strong>保存位置</strong>
                        <small
                            :title="settings.directory"
                            class="truncate"
                        >
                            {{ settings.directory }}
                        </small>
                    </div>
                    <button
                        :disabled="pending"
                        class="button"
                        @click="perform('directory')"
                    >
                        打开文件夹
                    </button>
                </div>
                <div class="setting">
                    <Film />
                    <div>
                        <strong>上次录屏</strong>
                        <small v-if="view.original">
                            {{ view.original.width }} × {{ view.original.height }} · {{ formatTime(view.original.durationUs) }}
                        </small>
                        <small v-else>本次启动后还没有保存录屏</small>
                    </div>
                    <button
                        :disabled="pending || !view.original || view.state !== 'idle'"
                        class="button"
                        @click="perform('edit')"
                    >
                        剪辑上次录屏
                    </button>
                </div>
            </div>
        </section>
    </template>
    <div
        v-else
        class="empty"
    >
        <button
            v-if="issue"
            class="button"
            @click="loadPreferences"
        >
            重新读取
        </button>
        <span v-else>正在读取偏好设置…</span>
    </div>
    <p
        v-if="issue"
        class="notice"
        role="alert"
    >
        {{ issue }}
    </p>
</template>

<style scoped>
h2 {
    margin-bottom: 6px;
    font-size: 13px;
    font-weight: 600;
}

.group {
    border: 1px solid var(--border);
    border-radius: var(--radius-large);
    background: var(--surface);
    padding-inline: 14px;
}

.setting {
    display: grid;
    grid-template-columns: 20px minmax(0, 1fr) auto;
    align-items: center;
    gap: 10px;
    min-height: 64px;
}

.setting + .setting {
    border-top: 1px solid var(--border);
}

.setting svg {
    color: var(--accent);
}

strong,
small {
    display: block;
}

strong {
    font-weight: 550;
}

small {
    font-size: 12px;
}

.button {
    min-height: 28px;
    min-width: 104px;
    font-size: 13px;
    padding-inline: 10px;
}

.toggle {
    width: 38px;
    height: 22px;
    padding: 2px;
    border-radius: var(--radius-large);
    justify-content: start;
    background: var(--muted);
}

.toggle:enabled:hover {
    background: var(--muted);
    filter: brightness(1.12);
}

.toggle[aria-checked='true'],
.toggle[aria-checked='true']:enabled:hover {
    background: #2373eb;
}

.toggle::after {
    content: '';
    width: 18px;
    height: 18px;
    background: white;
    border-radius: var(--radius-base);
    box-shadow: 0 1px 3px rgb(0 0 0 / 20%);
    transition: transform 150ms;
}

.toggle[aria-checked='true']::after {
    transform: translateX(16px);
}
</style>

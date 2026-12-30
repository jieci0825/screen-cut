<script setup lang="ts">
import { onMounted, ref, shallowRef } from 'vue'
import {
    AppWindow,
    CalendarDays,
    CircleCheck,
    CirclePause,
    CircleStop,
    Clock3,
    Folder,
    Frame,
    Gauge,
    HardDrive,
    Image,
    Keyboard,
    LetterText,
    Monitor,
    MousePointer2,
    MousePointerClick,
    PanelBottom,
    Scissors,
    Settings,
    Timer,
    Video,
    Volume2,
} from 'lucide-vue-next'

import { version as appVersion } from '../package.json'
import { desktopApi } from './bridge'
import { errorMessage } from './format'
import DurationSelect from './preferences/duration-select.vue'
import FilenameRule from './preferences/filename-rule.vue'
import InputPreview from './preferences/input-preview.vue'
import SaveLocation from './preferences/save-location.vue'
import SettingRow from './preferences/setting-row.vue'
import ShortcutField from './preferences/shortcut-field.vue'
import { COUNTDOWN_OPTIONS, FRAME_RATE_OPTIONS, RESOLUTION_HINTS, RESOLUTION_OPTIONS } from './recording-options'

import type {
    CompletionAction,
    FileSettings,
    InputEffects,
    PreferenceView,
    RecordingDefaults,
    ShortcutAction,
} from './bridge'

const SECTIONS = [
    {
        id: 'general',
        title: '通用',
        icon: Settings,
    },
    {
        id: 'recording',
        title: '录制偏好',
        icon: Video,
    },
    {
        id: 'input',
        title: '鼠标与按键',
        icon: MousePointer2,
    },
    {
        id: 'completion',
        title: '录制完成后',
        icon: CircleCheck,
    },
    {
        id: 'files',
        title: '文件管理',
        icon: Folder,
    },
] as const
const SHORTCUTS = [
    {
        id: 'showRecorder',
        label: '唤起录制面板',
        icon: AppWindow,
    },
    {
        id: 'togglePause',
        label: '暂停 / 继续录制',
        icon: CirclePause,
    },
    {
        id: 'stopRecording',
        label: '停止录制',
        icon: CircleStop,
    },
] as const
const DEFAULT_MODE_OPTIONS = {
    display: '全屏',
    region: '选区',
    window: '窗口',
    last: '沿用上次',
}
const CLICK_EFFECT_OPTIONS = {
    none: '无',
    ripple: '扩散波纹',
    highlight: '圆形高亮',
}
const POINTER_SIZE_OPTIONS = {
    100: '100%',
    150: '150%',
    200: '200%',
}
const KEY_POSITION_OPTIONS = {
    left: '左下角',
    center: '底部居中',
    right: '右下角',
}
const KEY_CONTENT_OPTIONS = {
    all: '全部按键',
    combinations: '仅组合键',
}
const KEY_DURATION_OPTIONS = {
    500: '0.5 秒',
    1000: '1 秒',
    2000: '2 秒',
}
const KEY_SIZE_OPTIONS = {
    80: '小',
    100: '中',
    120: '大',
}
const COMPLETION_ACTIONS: Record<CompletionAction, string> = {
    saveOnly: '仅保存原片',
    openEditor: '打开剪辑窗口',
    revealInFolder: '在文件夹中显示',
    copyToClipboard: '复制视频到剪贴板',
}

const active = shallowRef<(typeof SECTIONS)[number]>(SECTIONS[0])
const settings = ref<PreferenceView>()
const pending = ref(false)
const issue = ref('')

/** 从宿主读取真实偏好，设置窗口本身不请求录屏权限。 */
async function loadPreferences() {
    // 直接显示宿主读取到的偏好，避免打开设置时重置用户选择。
    issue.value = ''
    try {
        settings.value = await desktopApi.preferences()
    } catch (error) {
        issue.value = errorMessage(error)
    }
}

/** 仅在宿主注册并保存成功后更新快捷键，允许重试启动时被占用的组合。 */
async function saveShortcut(action: ShortcutAction, keys: string) {
    // 每次只修改一个操作，注册失败时继续显示原来的组合。
    if (!settings.value || pending.value) return
    issue.value = ''
    pending.value = true
    try {
        await desktopApi.setShortcut(action, keys)
        settings.value.shortcuts[action] = keys
        settings.value.shortcutIssues[action] = ''
    } catch (error) {
        issue.value = errorMessage(error)
    } finally {
        pending.value = false
    }
}

/** 保存录制提示音，写入失败时将开关恢复到原来的状态。 */
async function savePlaySound(enabled: unknown) {
    // 复选框会随点按立即切换，保存期间禁止重复提交。
    if (!settings.value || pending.value || typeof enabled !== 'boolean') return
    const previous = settings.value.playSound
    settings.value.playSound = enabled
    issue.value = ''
    pending.value = true
    try {
        await desktopApi.setPlaySound(enabled)
    } catch (error) {
        settings.value.playSound = previous
        issue.value = errorMessage(error)
    } finally {
        pending.value = false
    }
}

/** 按已保存的值合并本次修改，写入失败时恢复原来的开关和选项。 */
async function saveRecording(change: Partial<RecordingDefaults>) {
    // 开关会在点击时立即切换，保留修改前的值用于回退。
    if (!settings.value || pending.value) return
    const previous = settings.value.recording
    const next = {
        ...previous,
        ...change,
    }
    settings.value.recording = next
    issue.value = ''
    pending.value = true
    try {
        await desktopApi.setRecordingDefaults(next)
    } catch (error) {
        settings.value.recording = previous
        issue.value = errorMessage(error)
    } finally {
        pending.value = false
    }
}

/** 保存成功后让预览和下一次录制使用相同的显示参数。 */
async function saveEffects(change: Partial<InputEffects>) {
    // 保留未调整的选项，失败时继续显示上次保存的值。
    if (!settings.value || pending.value) return
    const next = {
        ...settings.value.effects,
        ...change,
    }
    issue.value = ''
    pending.value = true
    try {
        await desktopApi.setInputEffects(next)
        settings.value.effects = next
    } catch (error) {
        issue.value = errorMessage(error)
    } finally {
        pending.value = false
    }
}

/** 将文件管理的单项修改合并到已保存的规则，写入失败时还原预览和开关。 */
async function saveFiles(change: Partial<FileSettings>) {
    // 保存位置仍由系统选择器单独管理。
    if (!settings.value || pending.value) return
    const previous = settings.value.files
    const next = {
        ...previous,
        ...change,
    }
    settings.value.files = next
    issue.value = ''
    pending.value = true
    try {
        await desktopApi.setFileSettings(next)
    } catch (error) {
        settings.value.files = previous
        issue.value = errorMessage(error)
    } finally {
        pending.value = false
    }
}

/** 判断通用设置控件返回的值是否为录制完成后的操作。 */
function isCompletionAction(value: unknown): value is CompletionAction {
    // 下拉菜单提交的是操作标识，中文标签只用于展示。
    return typeof value === 'string' && Object.hasOwn(COMPLETION_ACTIONS, value)
}

/** 操作成功后再更新界面，避免写入失败时显示错误的偏好。 */
async function perform(action: 'completion' | 'directory' | 'changeDirectory', value?: string | boolean) {
    // 等待上一次目录操作或偏好写入完成再提交。
    if (!settings.value || pending.value) return
    issue.value = ''
    pending.value = true
    try {
        if (action === 'directory') {
            await desktopApi.openDirectory()
        } else if (action === 'changeDirectory') {
            // 系统选择器取消时，重新读取的仍是原来的目录。
            await desktopApi.changeSaveDirectory(value === true)
            settings.value = await desktopApi.preferences()
        } else if (action === 'completion' && isCompletionAction(value)) {
            // 保存成功后才切换选中项，失败时继续显示之前的操作。
            await desktopApi.setCompletionAction(value)
            settings.value.completionAction = value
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
    <main
        v-if="settings"
        class="preferences"
    >
        <aside>
            <div class="brand">
                <img
                    src="../resources/icon.png"
                    alt=""
                />
                Screen Cut
            </div>
            <nav aria-label="偏好设置">
                <button
                    v-for="section in SECTIONS"
                    :key="section.id"
                    :aria-current="active.id === section.id ? 'page' : undefined"
                    @click="active = section"
                >
                    <component :is="section.icon" />
                    {{ section.title }}
                </button>
            </nav>
            <p class="version">v{{ appVersion }}</p>
        </aside>

        <div class="content">
            <h1>{{ active.title }}</h1>
            <section v-show="active.id === 'general'">
                <h2>全局快捷键</h2>
                <div class="group">
                    <SettingRow
                        v-for="shortcut in SHORTCUTS"
                        :key="shortcut.id"
                        :icon="shortcut.icon"
                        :label="shortcut.label"
                        :hint="settings.shortcutIssues[shortcut.id]"
                    >
                        <ShortcutField
                            :model-value="settings.shortcuts[shortcut.id]"
                            :label="shortcut.label"
                            :disabled="pending"
                            @update:model-value="saveShortcut(shortcut.id, $event)"
                            @issue="issue = $event"
                        />
                    </SettingRow>
                </div>
                <p class="help">点按输入框，按下组合键或 F1 至 F12。按 Esc 取消，按退格键清除。</p>

                <h2>声音</h2>
                <div class="group">
                    <SettingRow
                        :model-value="settings.playSound"
                        :icon="Volume2"
                        label="录制提示音"
                        hint="开始录制时播放上行音，保存成功后播放下行音。"
                        :disabled="pending"
                        @update:model-value="savePlaySound"
                    />
                </div>
            </section>

            <section
                v-show="active.id === 'recording'"
                class="recording-settings"
            >
                <h2>开始录制</h2>
                <div class="group">
                    <SettingRow
                        :model-value="settings.recording.defaultMode"
                        :icon="Monitor"
                        label="默认录制方式"
                        hint="打开录制面板时预选的录制方式。"
                        :options="DEFAULT_MODE_OPTIONS"
                        :disabled="pending"
                        @update:model-value="saveRecording({ defaultMode: String($event) })"
                    />
                    <SettingRow
                        :model-value="settings.recording.rememberRegion"
                        :icon="Frame"
                        label="记住上次录制区域"
                        hint="下次在同一显示器上录制选区时，恢复上次的位置和尺寸。"
                        :disabled="pending"
                        @update:model-value="saveRecording({ rememberRegion: $event === true })"
                    />
                    <SettingRow
                        :model-value="String(settings.recording.countdownSeconds)"
                        :icon="Timer"
                        label="录制倒计时"
                        hint="开始前预留准备时间。"
                        :options="COUNTDOWN_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveRecording({ countdownSeconds: Number($event) })"
                    />
                    <SettingRow
                        :icon="Clock3"
                        label="定时录制"
                        hint="录满指定时长后自动停止，暂停期间不计时。"
                    >
                        <DurationSelect
                            :model-value="settings.recording.durationSeconds"
                            :disabled="pending"
                            @update:model-value="saveRecording({ durationSeconds: $event })"
                        />
                    </SettingRow>
                </div>

                <h2>视频</h2>
                <div class="group">
                    <SettingRow
                        :model-value="settings.recording.resolution"
                        :icon="Image"
                        label="录制画质"
                        :hint="RESOLUTION_HINTS[settings.recording.resolution]"
                        :options="RESOLUTION_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveRecording({ resolution: String($event) })"
                    />
                    <SettingRow
                        :model-value="String(settings.recording.frameRate)"
                        :icon="Gauge"
                        label="录制帧率"
                        hint="设置每秒录制的最大帧数。"
                        :options="FRAME_RATE_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveRecording({ frameRate: Number($event) })"
                    />
                </div>
                <p class="help">每次录制前都可以临时调整倒计时、定时录制、画质和帧率。</p>
            </section>

            <section v-show="active.id === 'input'">
                <InputPreview v-bind="settings.effects" />
                <h2>鼠标</h2>
                <div class="group">
                    <SettingRow
                        :model-value="settings.effects.clickEffect"
                        :icon="MousePointerClick"
                        label="鼠标点击效果"
                        :options="CLICK_EFFECT_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveEffects({ clickEffect: String($event) })"
                    />
                    <SettingRow
                        :model-value="String(settings.effects.pointerSize)"
                        :icon="MousePointer2"
                        label="鼠标指针大小"
                        :options="POINTER_SIZE_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveEffects({ pointerSize: Number($event) })"
                    />
                </div>

                <h2>按键</h2>
                <div class="group">
                    <SettingRow
                        :model-value="settings.effects.keyPosition"
                        :icon="PanelBottom"
                        label="按键显示位置"
                        :options="KEY_POSITION_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveEffects({ keyPosition: String($event) })"
                    />
                    <SettingRow
                        :model-value="settings.effects.keyContent"
                        :icon="Keyboard"
                        label="按键显示内容"
                        hint="「仅组合键」包含 Shift + 字母。"
                        :options="KEY_CONTENT_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveEffects({ keyContent: String($event) })"
                    />
                    <SettingRow
                        :model-value="String(settings.effects.keyDurationMs)"
                        :icon="Timer"
                        label="按键停留时间"
                        :options="KEY_DURATION_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveEffects({ keyDurationMs: Number($event) })"
                    />
                    <SettingRow
                        :model-value="String(settings.effects.keySize)"
                        :icon="LetterText"
                        label="按键显示大小"
                        :options="KEY_SIZE_OPTIONS"
                        :disabled="pending"
                        segmented
                        @update:model-value="saveEffects({ keySize: Number($event) })"
                    />
                </div>
                <p class="help">下次录制时生效。请在录制面板开启「录制鼠标光标」或「显示按键」。</p>
            </section>

            <section v-show="active.id === 'completion'">
                <h2>保存录屏</h2>
                <div class="group">
                    <SettingRow
                        :model-value="settings.completionAction"
                        :icon="Scissors"
                        label="完成后的操作"
                        hint="所有操作都会保留原始录屏。"
                        :options="COMPLETION_ACTIONS"
                        :disabled="pending"
                        @update:model-value="perform('completion', $event)"
                    />
                </div>
            </section>

            <section v-show="active.id === 'files'">
                <h2>保存与导出</h2>
                <div class="group">
                    <SaveLocation
                        :directory="settings.directory"
                        :can-reset="settings.canResetDirectory"
                        :pending="pending"
                        @open="perform('directory')"
                        @change="perform('changeDirectory', $event)"
                    />
                    <SettingRow
                        :model-value="settings.files.groupByDate"
                        :icon="CalendarDays"
                        label="按日期自动创建文件夹"
                        hint="按开始录制的日期将原片存入 YYYY-MM-DD 文件夹。"
                        :disabled="pending"
                        @update:model-value="saveFiles({ groupByDate: $event === true })"
                    />
                    <SettingRow
                        :model-value="settings.files.warnLowSpace"
                        :icon="HardDrive"
                        label="磁盘空间不足提醒"
                        hint="低于 2 GB 时，录制或导出前弹窗，录制中在菜单栏或托盘提醒。"
                        :disabled="pending"
                        @update:model-value="saveFiles({ warnLowSpace: $event === true })"
                    />
                </div>

                <h2>文件命名规则</h2>
                <div class="group">
                    <FilenameRule
                        :files="settings.files"
                        :disabled="pending"
                        @change="saveFiles"
                    />
                </div>
            </section>
            <p
                v-if="issue"
                class="notice"
                role="alert"
            >
                {{ issue }}
            </p>
        </div>
    </main>
    <main v-else>
        <div class="empty">
            <p>{{ issue || '正在读取偏好设置…' }}</p>
            <button
                v-if="issue"
                class="button"
                @click="loadPreferences"
            >
                重新读取
            </button>
        </div>
    </main>
</template>

<style scoped>
main {
    --radius-small: 2px;
    --radius-base: 4px;
    --radius-large: 6px;
}

.preferences {
    display: grid;
    grid-template-columns: 184px minmax(0, 1fr);
    grid-template-rows: minmax(0, 1fr);
    padding: 0;
    gap: 0;
}

aside,
.content {
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
}

aside {
    background: light-dark(#edf0f5, #20232a);
    border-right: 1px solid var(--border);
    padding: 18px 12px;
}

.brand {
    display: flex;
    align-items: center;
    gap: 8px;
    padding-left: 6px;
    font-size: 16px;
    font-weight: 650;
    letter-spacing: -0.3px;
}

.brand img {
    width: 40px;
    height: 40px;
}

nav {
    display: grid;
    gap: 4px;
    margin-top: 20px;
}

nav button {
    justify-content: flex-start;
    gap: 11px;
    height: 38px;
    padding-inline: 12px;
    font-weight: 500;
}

nav button svg {
    color: var(--muted);
}

nav button[aria-current] {
    color: white;
    background: #2368dc;
}

nav button[aria-current] svg {
    color: inherit;
}

.version {
    margin-top: auto;
    border-top: 1px solid var(--border);
    padding-top: 12px;
    text-align: center;
    font-size: 12px;
    color: var(--muted);
}

h1 {
    padding: 22px 26px 18px;
}

section {
    overflow-y: auto;
    padding: 0 26px 22px;
}

.recording-settings {
    --setting-padding-block: 6px;
    --setting-dropdown-width: 116px;
}

h2 {
    margin-bottom: 7px;
    font-size: 13px;
    font-weight: 600;
}

h2:not(:first-child) {
    margin-top: 18px;
}

.group {
    padding-inline: 15px;
    border: 1px solid var(--border);
    border-radius: var(--radius-large);
    background: var(--surface);
}

.help {
    margin-top: 8px;
    font-size: 12px;
    color: var(--muted);
}

.button {
    min-height: 29px;
    font-size: 13px;
}

.notice {
    margin: 0 26px 18px;
}
</style>

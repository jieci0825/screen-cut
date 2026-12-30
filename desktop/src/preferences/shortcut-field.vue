<script setup lang="ts">
import { computed, onUnmounted, shallowRef, useTemplateRef } from 'vue'
import { Keyboard } from 'lucide-vue-next'

import { desktopApi } from '../bridge'
import { errorMessage } from '../format'

const props = defineProps<{
    modelValue: string
    label: string
    disabled: boolean
}>()
const emit = defineEmits<{
    'update:modelValue': [keys: string]
    issue: [message: string]
}>()

const MAC_MODIFIERS: Record<string, string> = {
    Ctrl: '⌃',
    Alt: '⌥',
    Shift: '⇧',
    Super: '⌘',
}
// 使用物理键位，避免 Shift 或 Option 把标点变成另一个字符。
const KEY_NAMES: Record<string, string> = {
    Minus: '-',
    Equal: '=',
    BracketLeft: '[',
    BracketRight: ']',
    Backslash: '\\',
    Semicolon: ';',
    Quote: "'",
    Backquote: '`',
    Comma: ',',
    Period: '.',
    Slash: '/',
    NumpadDecimal: 'NumDec',
    NumpadAdd: 'NumAdd',
    NumpadSubtract: 'NumSub',
    NumpadMultiply: 'NumMult',
    NumpadDivide: 'NumDiv',
}

const isMac = window.mygo?.platform === 'darwin'
const input = useTemplateRef<HTMLInputElement>('input')
const capture = shallowRef<AbortController>()
const shortcut = computed(() => {
    // 保留宿主识别的组合字符串，只在显示时转换平台符号。
    const keys = props.modelValue.split('+')
    if (isMac) return keys.map((key) => MAC_MODIFIERS[key] ?? key).join(' ')
    return keys.map((key) => (key === 'Super' ? 'Win' : key)).join(' + ')
})

/** 失焦时取消宿主等待，切换到其他应用后恢复全局快捷键。 */
function stopListening() {
    // 清除本次录入的按键提示，同时移除窗口失焦监听。
    if (!capture.value) return
    emit('issue', '')
    capture.value.abort()
    capture.value = undefined
}

/** 系统已注册的组合会先到达宿主，录入时也作为候选键处理。 */
async function startListening() {
    // 绑定本次聚焦的生命周期，忽略其他输入框和已取消的响应。
    emit('issue', '')
    capture.value = new AbortController()
    const { signal } = capture.value
    window.addEventListener('blur', () => input.value?.blur(), { signal })
    try {
        const keys = await desktopApi.captureShortcut.with({ signal })()
        if (signal.aborted) return
        input.value?.blur()
        emit('update:modelValue', keys)
    } catch (error) {
        if (signal.aborted) return
        input.value?.blur()
        emit('issue', errorMessage(error))
    }
}

/** 将尚未注册的组合键转换为 MyGo 的快捷键格式。 */
function captureShortcut(event: KeyboardEvent) {
    // 保留 Tab 切换焦点，修饰键按下后等待主键。
    if (event.key === 'Tab') return
    event.preventDefault()
    if (event.repeat || event.isComposing) return
    if (['Control', 'Alt', 'Shift', 'Meta', 'AltGraph'].includes(event.key)) return

    // 取消时保留原组合，删除键清空当前一项。
    if (['Escape', 'Delete', 'Backspace'].includes(event.key)) {
        input.value?.blur()
        if (event.key !== 'Escape') emit('update:modelValue', '')
        return
    }

    // 单独的字符或只带 Shift 的字符会影响正常输入，留在录入状态等待重试。
    const code = event.code
    if (!event.ctrlKey && !event.altKey && !event.metaKey && !/^F([1-9]|1[0-2])$/.test(code)) {
        const modifiers = isMac ? '⌘、⌥ 或 ⌃' : 'Ctrl、Alt 或 Win'
        emit('issue', `请搭配 ${modifiers}，或使用 F1 至 F12。`)
        return
    }

    // 字母、数字和方向键去掉浏览器的键名前缀，小键盘与主键盘分开注册。
    const key = KEY_NAMES[code] ?? code.replace(/^(Key|Digit|Arrow)/, '').replace(/^Numpad(\d)$/, 'Num$1')
    const keys = [
        event.ctrlKey && 'Ctrl',
        event.altKey && 'Alt',
        event.shiftKey && 'Shift',
        event.metaKey && 'Super',
        key,
    ]
        .filter(Boolean)
        .join('+')
    input.value?.blur()
    emit('update:modelValue', keys)
}

onUnmounted(stopListening)
</script>

<template>
    <label class="shortcut">
        <Keyboard aria-hidden="true" />
        <input
            ref="input"
            :aria-label="label + '快捷键'"
            :title="shortcut"
            :value="capture ? '' : shortcut"
            :placeholder="capture ? '请按下组合键' : '未设置'"
            :disabled="disabled"
            readonly
            @focus="startListening"
            @blur="stopListening"
            @keydown="captureShortcut"
        />
    </label>
</template>

<style scoped>
.shortcut {
    position: relative;
}

svg {
    position: absolute;
    top: 50%;
    left: 10px;
    transform: translateY(-50%);
    color: var(--muted);
    pointer-events: none;
}

input {
    width: 178px;
    height: 30px;
    padding: 0 8px 0 32px;
    text-align: center;
    text-overflow: ellipsis;
    font-size: 13px;
    border-radius: var(--radius-base);
    border: 1px solid var(--border);
    background: transparent;
    cursor: pointer;
}

input::placeholder {
    color: var(--muted);
}

input:hover {
    background: var(--fill);
}

input:focus {
    outline: none;
    background: var(--tint);
    border-color: var(--focus-border);
}

.shortcut:focus-within svg,
input:focus::placeholder {
    color: var(--accent);
}
</style>

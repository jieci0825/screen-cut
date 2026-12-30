<script setup lang="ts">
import { ref } from 'vue'
import { Keyboard } from 'lucide-vue-next'

defineProps<{
    label: string
}>()

const isMac = window.mygo?.platform === 'darwin'
const shortcut = ref('')
const isListening = ref(false)

/** 仅在输入框聚焦时预览组合键，离开后不再接收按键。 */
function captureShortcut(event: KeyboardEvent) {
    // 保留 Tab 切换焦点，修饰键按下后等待主键。
    if (event.key === 'Tab') return
    event.preventDefault()
    if (event.repeat || ['Control', 'Alt', 'Shift', 'Meta'].includes(event.key)) return

    // 取消时保留原组合，删除键清空当前一项。
    if (event.key === 'Delete' || event.key === 'Backspace') {
        shortcut.value = ''
    } else if (event.key !== 'Escape') {
        // 按物理键显示字母，避免 Option 组合生成特殊字符。
        const key = /^(Key[A-Z]|Digit\d)$/.test(event.code) ? event.code.slice(-1) : event.key
        shortcut.value = [
            event.ctrlKey && (isMac ? '⌃' : 'Ctrl'),
            event.altKey && (isMac ? '⌥' : 'Alt'),
            event.shiftKey && (isMac ? '⇧' : 'Shift'),
            event.metaKey && (isMac ? '⌘' : 'Win'),
            key === ' ' ? 'Space' : key,
        ]
            .filter(Boolean)
            .join(isMac ? ' ' : ' + ')
    }

    // 录入一次后立即结束，避免后续输入覆盖已选的组合。
    const input = event.currentTarget as HTMLInputElement
    input.blur()
}
</script>

<template>
    <label class="shortcut">
        <Keyboard aria-hidden="true" />
        <input
            :aria-label="label + '快捷键'"
            :title="shortcut"
            :value="isListening ? '' : shortcut"
            :placeholder="isListening ? '请按下组合键' : '未设置'"
            readonly
            @focus="isListening = true"
            @blur="isListening = false"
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

<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef } from 'vue'

import SettingSelect from './setting-select.vue'

defineProps<{
    compact?: boolean
    disabled?: boolean
}>()
const seconds = defineModel<number>({ required: true })

const PRESETS: Record<string, string> = {
    0: '关闭',
    300: '5 分钟',
    600: '10 分钟',
    1800: '30 分钟',
    3600: '60 分钟',
}
const UNITS = ['时', '分', '秒']
const dialog = useTemplateRef<HTMLDialogElement>('dialog')
const parts = ref(splitTime(0))
const options = computed(() => {
    // 自定义时长保留当前值和重新编辑入口。
    const items: Record<string, string> = { ...PRESETS }
    if (!items[seconds.value]) items[seconds.value] = splitTime(seconds.value).join(':')
    items.custom = '自定义…'
    return items
})
const duration = computed(() => Number(parts.value[0]) * 3600 + Number(parts.value[1]) * 60 + Number(parts.value[2]))
const issue = computed(() => {
    if (parts.value.some((part) => !/^\d{1,2}$/.test(part))) return '请输入两位以内的数字。'
    if (Number(parts.value[1]) > 59 || Number(parts.value[2]) > 59) return '分钟和秒应在 0 到 59 之间。'
    return duration.value ? '' : '请设置录制时长。'
})

/** 按时、分、秒拆开，以两位数字展示和编辑。 */
function splitTime(total: number) {
    // 不把超过一小时的时长累计到分钟。
    const values = [Math.floor(total / 3600), Math.floor(total / 60) % 60, total % 60]
    return values.map((part) => String(part).padStart(2, '0'))
}

/** 预设直接生效，自定义输入只在确定后提交。 */
async function choose(value: string) {
    // 从关闭进入编辑时先给出一分钟，取消不会改变开关状态。
    if (value === 'custom') {
        parts.value = splitTime(seconds.value || 60)
        // 先更新三个输入框，再由系统聚焦并选中第一段数字。
        await nextTick()
        dialog.value?.showModal()
        return
    }
    seconds.value = Number(value)
}

/** 校验成功后把整秒值交给所在窗口。 */
function confirmDuration() {
    // 全零不能用于关闭定时，避免无意中录制过长。
    if (issue.value) return
    dialog.value?.close()
    seconds.value = duration.value
}
</script>

<template>
    <SettingSelect
        :model-value="String(seconds)"
        label="定时录制"
        title="录满指定时长后自动停止，暂停期间不计时"
        :options="options"
        :compact="compact"
        :disabled="disabled"
        :class="{ dropdown: !compact }"
        @update:model-value="choose"
    >
        <slot />
    </SettingSelect>
    <dialog
        ref="dialog"
        aria-label="自定义录制时长"
        @keydown.esc.stop
    >
        <form @submit.prevent="confirmDuration">
            <h3>自定义录制时长</h3>
            <small>录满指定时长后自动停止，暂停期间不计时。</small>
            <div class="fields">
                <label
                    v-for="(unit, index) in UNITS"
                    :key="unit"
                >
                    <input
                        v-model="parts[index]"
                        :aria-label="unit"
                        inputmode="numeric"
                        maxlength="2"
                        @focus="($event.target as HTMLInputElement).select()"
                    />
                    {{ unit }}
                </label>
            </div>
            <p
                v-if="issue"
                class="notice"
                role="alert"
            >
                {{ issue }}
            </p>
            <div class="actions">
                <button
                    type="button"
                    class="button"
                    @click="dialog?.close()"
                >
                    取消
                </button>
                <button
                    type="submit"
                    class="button primary"
                    :disabled="!!issue"
                >
                    确定
                </button>
            </div>
        </form>
    </dialog>
</template>

<style scoped>
.dropdown {
    width: 154px;
}

dialog {
    max-width: calc(100vw - 24px);
    padding: 20px;
    color: var(--text);
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: var(--radius-large);
    box-shadow: 0 12px 38px rgb(0 0 0 / 24%);
}

dialog::backdrop {
    background: rgb(8 12 22 / 32%);
}

h3 {
    margin: 0 0 5px;
    font-size: 16px;
}

.fields,
.actions,
label {
    display: flex;
    align-items: center;
    gap: 8px;
}

.fields {
    margin-top: 18px;
    justify-content: space-between;
}

label {
    color: var(--muted);
    min-width: 0;
}

input {
    width: 54px;
    min-width: 0;
    padding: 6px;
    text-align: center;
    font-size: 18px;
    color: var(--text);
    border: 1px solid var(--border);
    border-radius: var(--radius-base);
    background: var(--fill);
}

.notice {
    margin-top: 8px;
    font-size: 12px;
}

.actions {
    justify-content: flex-end;
    margin-top: 20px;
}

.button {
    min-height: 30px;
    font-size: 13px;
}
</style>

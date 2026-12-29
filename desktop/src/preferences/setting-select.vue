<script setup lang="ts">
import { computed, ref, useId, useTemplateRef } from 'vue'
import { Check, ChevronDown } from 'lucide-vue-next'

const props = defineProps<{
    label: string
    options: string[] | Record<string, string>
    disabled?: boolean
}>()
const value = defineModel<string>({ required: true })

const listId = useId()
const trigger = useTemplateRef<HTMLButtonElement>('trigger')
const activeIndex = ref(-1)
const opensUp = ref(false)
const isOpen = computed(() => activeIndex.value >= 0)
const values = computed(() => (Array.isArray(props.options) ? props.options : Object.keys(props.options)))

/** 普通选项直接显示值，日期和时间格式显示分隔符对应的示例。 */
function optionLabel(key: string) {
    // 空字符串也可以代表不使用分隔符。
    return Array.isArray(props.options) ? key : props.options[key]
}

/** 从当前选中项展开菜单，靠近窗口底部时向上展开。 */
function openMenu() {
    // 主动聚焦按钮，让鼠标点按和键盘操作共用失焦关闭行为。
    const button = trigger.value
    if (!button || props.disabled) return
    button.focus()
    const bounds = button.getBoundingClientRect()
    opensUp.value = bounds.top > window.innerHeight - bounds.bottom
    activeIndex.value = Math.max(0, values.value.indexOf(value.value))
}

/** 收起菜单并丢弃尚未确认的高亮。 */
function closeMenu() {
    // 下次展开时重新从外部传入的值定位。
    activeIndex.value = -1
}

/** 只在点击或按键确认时提交选择。 */
function choose(index: number) {
    // 相同的选项不重复触发宿主保存。
    const next = values.value[index]
    if (!props.disabled && next !== undefined && next !== value.value) value.value = next
    closeMenu()
}

/** 键盘浏览时焦点保留在按钮上，Tab 仍可正常离开控件。 */
function navigate(event: KeyboardEvent) {
    // 收起时由按钮原有的回车和空格行为打开菜单。
    const key = event.key
    if (isOpen.value && (key === 'Enter' || key === ' ')) {
        event.preventDefault()
        choose(activeIndex.value)
        return
    }

    // 方向键首次按下展开菜单，之后只移动高亮。
    if (!['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(key)) return
    event.preventDefault()
    const last = values.value.length - 1
    if (!isOpen.value) openMenu()
    else if (key === 'ArrowUp') activeIndex.value = Math.max(0, activeIndex.value - 1)
    else if (key === 'ArrowDown') activeIndex.value = Math.min(last, activeIndex.value + 1)
    if (key === 'Home') activeIndex.value = 0
    if (key === 'End') activeIndex.value = last
}
</script>

<template>
    <div class="choice">
        <button
            ref="trigger"
            type="button"
            role="combobox"
            :aria-label="label"
            :aria-controls="listId"
            :aria-expanded="isOpen"
            :aria-activedescendant="isOpen ? listId + '-' + activeIndex : undefined"
            :disabled="disabled"
            @click="isOpen ? closeMenu() : openMenu()"
            @keydown="navigate"
            @keydown.esc.prevent="closeMenu"
            @blur="closeMenu"
        >
            <span class="truncate">{{ optionLabel(value) }}</span>
            <ChevronDown aria-hidden="true" />
        </button>
        <div
            v-show="isOpen"
            :id="listId"
            role="listbox"
            :aria-label="label"
            class="menu"
            :class="{ above: opensUp }"
            @mousedown.prevent
        >
            <div
                v-for="(item, index) in values"
                :id="listId + '-' + index"
                :key="item"
                role="option"
                :aria-selected="value === item"
                class="option"
                :class="{ active: activeIndex === index }"
                @mouseenter="activeIndex = index"
                @click="choose(index)"
            >
                <span class="truncate">{{ optionLabel(item) }}</span>
                <Check
                    v-if="value === item"
                    aria-hidden="true"
                />
            </div>
        </div>
    </div>
</template>

<style scoped>
.choice {
    position: relative;
    min-width: 0;
    font-size: 13px;
    font-weight: 400;
}

button,
.option {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 5px;
    height: 30px;
    border-radius: var(--radius-base);
}

button {
    width: 100%;
    padding: 0 8px 0 10px;
    border: 1px solid var(--border);
    background: var(--surface);
    font-weight: inherit;
}

svg {
    width: 15px;
    height: 15px;
}

button svg {
    color: var(--muted);
    transition: transform 120ms;
}

button[aria-expanded='true'] {
    border-color: var(--accent);
}

button[aria-expanded='true'] svg {
    color: var(--accent);
    transform: rotate(180deg);
}

.menu {
    position: absolute;
    z-index: 1;
    top: calc(100% + 4px);
    inset-inline: 0;
    padding: 4px;
    border: 1px solid var(--border);
    border-radius: var(--radius-large);
    background: var(--surface);
    box-shadow: 0 6px 18px light-dark(rgb(23 36 58 / 14%), rgb(0 0 0 / 34%));
}

.menu.above {
    top: auto;
    bottom: calc(100% + 4px);
}

.option {
    padding-inline: 7px;
    cursor: pointer;
}

.option.active {
    background: var(--fill);
}

.option[aria-selected='true'] {
    color: var(--accent);
    font-weight: 550;
}

.option.active[aria-selected='true'] {
    background: var(--tint);
}

.option svg {
    stroke-width: 2.4;
}
</style>

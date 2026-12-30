<script setup lang="ts">
import { computed, ref, shallowRef, useId, useTemplateRef, watch } from 'vue'
import { Check, ChevronDown } from 'lucide-vue-next'

import type { CSSProperties } from 'vue'

const props = defineProps<{
    label: string
    options: string[] | Record<string, string>
    disabled?: boolean
    compact?: boolean
}>()
const value = defineModel<string>({ required: true })

const listId = useId()
const trigger = useTemplateRef<HTMLButtonElement>('trigger')
const menu = useTemplateRef<HTMLElement>('menu')
const activeIndex = ref(-1)
const menuStyle = shallowRef<CSSProperties>()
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

    // 菜单挂到窗口根部，避开可拖动面板和偏好设置滚动区的裁剪。
    const bounds = button.getBoundingClientRect()
    const above = bounds.top > window.innerHeight - bounds.bottom
    const space = above ? bounds.top : window.innerHeight - bounds.bottom
    const width = Math.min(window.innerWidth - 16, props.compact ? 148 : bounds.width)
    menuStyle.value = {
        width: width + 'px',
        left: Math.max(8, bounds.right - width) + 'px',
        top: above ? undefined : bounds.bottom + 4 + 'px',
        bottom: above ? window.innerHeight - bounds.top + 4 + 'px' : undefined,
        maxHeight: space - 12 + 'px',
    }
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
    if (isOpen.value && key === 'Escape') {
        event.preventDefault()
        event.stopPropagation()
        closeMenu()
        return
    }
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

/** 只在触发按钮随页面移位时关闭菜单。 */
function onScroll(event: Event) {
    // 小屏幕上允许单独滚动菜单本身。
    if (event.target !== menu.value) closeMenu()
}

watch(isOpen, (open, _, onCleanup) => {
    if (!open) return
    window.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', closeMenu)
    onCleanup(() => {
        window.removeEventListener('scroll', onScroll, true)
        window.removeEventListener('resize', closeMenu)
    })
})
watch(
    activeIndex,
    (index) => {
        // 上下键、Home 和 End 移动高亮时，确保受限高度的菜单仍能看到选项。
        if (index >= 0) menu.value?.children[index]?.scrollIntoView({ block: 'nearest' })
    },
    { flush: 'post' },
)
</script>

<template>
    <div
        class="choice"
        :class="{ compact }"
    >
        <button
            ref="trigger"
            type="button"
            role="combobox"
            :aria-label="label"
            :aria-controls="isOpen ? listId : undefined"
            :aria-expanded="isOpen"
            :aria-activedescendant="isOpen ? listId + '-' + activeIndex : undefined"
            :disabled="disabled"
            @click="isOpen ? closeMenu() : openMenu()"
            @keydown="navigate"
            @blur="closeMenu"
        >
            <slot />
            <span class="value">
                <span class="truncate">{{ optionLabel(value) }}</span>
                <ChevronDown aria-hidden="true" />
            </span>
        </button>
        <Teleport to="body">
            <div
                v-if="isOpen"
                :id="listId"
                ref="menu"
                role="listbox"
                :aria-label="label"
                class="menu"
                :style="menuStyle"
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
        </Teleport>
    </div>
</template>

<style scoped>
.choice {
    min-width: 0;
    font-size: 13px;
    font-weight: 400;
}

.dropdown {
    width: var(--setting-dropdown-width, 154px);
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

.value {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 5px;
    min-width: 0;
    width: 100%;
}

.compact {
    display: flex;
}

.compact button {
    height: auto;
    padding: 0 8px;
    border: 0;
    background: transparent;
    justify-content: flex-start;
    gap: 8px;
    font-weight: 450;
}

.compact .value {
    margin-left: auto;
    width: 90px;
    padding: 3px 6px 3px 8px;
    border-radius: var(--radius-small);
    font-size: 12px;
    font-weight: 500;
    background: var(--fill);
}

.compact button[aria-expanded='true'] .value {
    color: var(--accent);
}

svg {
    width: 15px;
    height: 15px;
}

.value svg {
    color: var(--muted);
    transition: transform 120ms;
}

button[aria-expanded='true'] {
    border-color: var(--focus-border);
}

button[aria-expanded='true'] .value svg {
    color: var(--accent);
    transform: rotate(180deg);
}

.menu {
    position: fixed;
    z-index: 10;
    overflow-y: auto;
    font-size: 13px;
    padding: 4px;
    border: 1px solid var(--border);
    border-radius: var(--radius-large);
    background: var(--surface);
    box-shadow: 0 6px 18px light-dark(rgb(23 36 58 / 14%), rgb(0 0 0 / 34%));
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

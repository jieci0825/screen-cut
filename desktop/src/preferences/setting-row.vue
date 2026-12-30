<script setup lang="ts">
import { computed } from 'vue'

import SettingSelect from './setting-select.vue'

import type { Component } from 'vue'

const props = defineProps<{
    icon: Component
    label: string
    hint?: string
    options?: string[] | Record<string, string>
    segmented?: boolean
    disabled?: boolean
}>()
const value = defineModel<string | boolean>()
const segments = computed(() => {
    // 预览项沿用文字值，录制参数只提交对应的设置键。
    if (!Array.isArray(props.options)) return props.options
    return Object.fromEntries(props.options.map((option) => [option, option]))
})
</script>

<template>
    <div class="setting">
        <component
            :is="icon"
            aria-hidden="true"
        />
        <div class="detail">
            <strong
                :title="label"
                class="truncate"
            >
                {{ label }}
            </strong>
            <small
                v-if="hint"
                :title="hint"
                class="truncate"
            >
                {{ hint }}
            </small>
        </div>
        <slot>
            <input
                v-if="typeof value === 'boolean'"
                v-model="value"
                type="checkbox"
                role="switch"
                :aria-label="label"
                :disabled="disabled"
                class="toggle"
            />
            <div
                v-else-if="segmented"
                role="group"
                :aria-label="label"
                class="segments"
            >
                <button
                    v-for="(option, key) in segments"
                    :key="key"
                    :aria-pressed="value === key"
                    :disabled="disabled"
                    @click="value = key"
                >
                    {{ option }}
                </button>
            </div>
            <SettingSelect
                v-else-if="options && typeof value === 'string'"
                v-model="value"
                :label="label"
                :options="options"
                :disabled="disabled"
                class="dropdown"
            />
        </slot>
    </div>
</template>

<style scoped>
.setting {
    display: grid;
    grid-template-columns: 18px minmax(0, 1fr) auto;
    align-items: center;
    gap: 11px;
    min-height: 48px;
    padding-block: var(--setting-padding-block, 9px);
}

.setting + .setting {
    border-top: 1px solid var(--border);
}

.setting > svg {
    color: var(--accent);
}

.detail {
    display: grid;
    min-width: 0;
    gap: 2px;
}

strong {
    font-weight: 550;
}

small {
    font-size: 12px;
}

.toggle {
    appearance: none;
    width: 36px;
    height: 21px;
    margin: 0;
    padding: 2px;
    border-radius: var(--radius-large);
    background: light-dark(#a3acbb, #5b6270);
    cursor: pointer;
    transition: background-color 140ms;
}

.toggle:checked {
    background: #2373eb;
}

.toggle::before {
    content: '';
    display: block;
    width: 17px;
    height: 17px;
    border-radius: var(--radius-base);
    background: white;
    box-shadow: 0 1px 3px rgb(0 0 0 / 20%);
    transition: transform 140ms;
}

.toggle:checked::before {
    transform: translateX(15px);
}

.segments {
    display: grid;
    grid-auto-flow: column;
    grid-auto-columns: 1fr;
    width: 232px;
    padding: 2px;
    border-radius: var(--radius-large);
    background: var(--fill);
}

.segments button {
    padding: 2px 6px;
    color: var(--muted);
    font-size: 13px;
    font-weight: 500;
    border-radius: var(--radius-base);
}

.segments button:hover,
.segments [aria-pressed='true'] {
    color: var(--text);
}

.segments button[aria-pressed='true'] {
    background: light-dark(white, #515968);
    box-shadow: 0 1px 3px rgb(0 0 0 / 15%);
}

.dropdown {
    width: 154px;
}
</style>

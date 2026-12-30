<script setup lang="ts">
import { computed, ref } from 'vue'
import { AppWindow, Check, Search } from 'lucide-vue-next'

import { formatDimensions } from '../format'

import type { Source } from '../bridge'

const props = defineProps<{
    windows: Source[]
    selectedId: string
}>()
const emit = defineEmits<{
    select: [source: Source]
}>()

const query = ref('')
const matches = computed(() => {
    const keyword = query.value.toLowerCase().trim()
    return props.windows.filter((item) => item.name.toLowerCase().includes(keyword))
})
</script>

<template>
    <section class="window-list">
        <label class="row">
            <Search />
            <input
                v-model="query"
                type="search"
                autofocus
                placeholder="搜索应用或窗口标题"
                aria-label="搜索录制窗口"
            />
        </label>
        <div class="results">
            <button
                v-for="source in matches"
                :key="source.id"
                :aria-pressed="source.id === selectedId"
                :title="source.name"
                @click="emit('select', source)"
            >
                <AppWindow />
                <span class="truncate">{{ source.name }}</span>
                <small>{{ formatDimensions(source, source.scale) }}</small>
                <Check v-if="source.id === selectedId" />
            </button>
            <p v-if="!matches.length">{{ query ? '没有匹配的窗口' : '暂无可录制窗口，请打开应用后刷新' }}</p>
        </div>
    </section>
</template>

<style scoped>
.window-list {
    height: var(--panel-content-height);
    display: flex;
    flex-direction: column;
    padding: 10px;
    gap: 6px;
}

label {
    padding: 6px 10px;
    background: rgb(0 0 0 / 18%);
    border: 1px solid var(--border);
    border-radius: var(--radius-base);
}

label:focus-within {
    border-color: var(--focus-border);
}

input {
    flex: 1;
    border: 0;
    outline: 0;
    background: transparent;
}

.results {
    overflow: auto;
}

button {
    display: grid;
    grid-template-columns: 18px 1fr auto 17px;
    width: 100%;
    padding: 7px 10px;
    text-align: left;
    font-weight: 450;
}

small,
p {
    font-size: 12px;
    color: var(--muted);
}

p {
    text-align: center;
    margin-top: 26px;
}

button[aria-pressed='true'],
svg {
    color: var(--accent);
}
</style>

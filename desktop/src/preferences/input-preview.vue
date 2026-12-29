<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { MousePointer2, RotateCcw } from 'lucide-vue-next'

const props = defineProps<{
    clickEffect: string
    pointerSize: string
    keyPosition: string
    keyContent: string
    keyDuration: string
    keySize: string
}>()

const replay = ref(0)
const modifier = window.mygo?.platform === 'darwin' ? '⌘' : 'Ctrl'
const previewStyle = computed(() => ({
    '--pointer-scale': parseFloat(props.pointerSize) / 100,
    '--hold-time': parseFloat(props.keyDuration) + 's',
    '--key-align': props.keyPosition === '左下角' ? 'start' : props.keyPosition === '右下角' ? 'end' : 'center',
    '--key-size': props.keySize === '小' ? '12px' : props.keySize === '大' ? '18px' : '15px',
}))

// 每次调整后恢复静态示例，只有点按预览才让按键按设定时间消失。
watch(props, () => {
    replay.value = 0
})
</script>

<template>
    <button
        aria-label="预览鼠标点击和按键停留效果"
        class="preview"
        :style="previewStyle"
        @click="replay++"
    >
        <span
            :key="replay"
            class="scene"
            :class="{ playing: replay > 0 }"
        >
            <span
                class="pointer"
                :class="{
                    ripple: clickEffect === '扩散波纹',
                    highlight: clickEffect === '圆形高亮',
                }"
            >
                <MousePointer2 fill="white" />
            </span>
            <kbd>
                <span v-if="keyContent === '仅组合键'">{{ modifier }}</span>
                C
            </kbd>
        </span>
        <span class="replay">
            <RotateCcw />
            点击此区域预览效果
        </span>
    </button>
</template>

<style scoped>
.preview,
.preview:enabled:hover {
    position: relative;
    display: block;
    width: 100%;
    height: 94px;
    overflow: hidden;
    border-radius: var(--radius-large);
    background:
        radial-gradient(circle, rgb(255 255 255 / 16%) 0.8px, transparent 1px) 0 0 / 13px 13px,
        linear-gradient(115deg, #263c7e, #3768bf 58%, #3154a3);
}

.scene {
    position: absolute;
    inset: 0;
    display: flex;
    justify-content: var(--key-align);
    align-items: end;
    padding: 12px 15px;
}

.pointer {
    position: absolute;
    top: 32px;
    left: 32%;
}

.pointer svg {
    position: absolute;
    left: -4px;
    top: -4px;
    width: 23px;
    height: 23px;
    color: #172340;
    transform: scale(var(--pointer-scale));
    transform-origin: 4px 4px;
    filter: drop-shadow(0 1px 1px rgb(0 0 0 / 30%));
}

.pointer::before {
    content: '';
    position: absolute;
    left: -25px;
    top: -25px;
    width: 50px;
    height: 50px;
}

.ripple::before {
    background: radial-gradient(circle, transparent 50%, #c8eaff 52% 56%, transparent 58%);
}

.highlight::before {
    background: radial-gradient(circle, #ffe770c9 52%, transparent 55%);
}

.playing .ripple::before {
    animation: ripple 560ms ease-out forwards;
}

kbd {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 0.2em 0.75em;
    border: 1px solid rgb(255 255 255 / 24%);
    border-radius: var(--radius-base);
    background: rgb(12 23 48 / 80%);
    color: white;
    font: inherit;
    font-size: var(--key-size);
}

.playing kbd,
.playing .highlight::before {
    animation: fade 200ms var(--hold-time) forwards;
}

.playing .highlight::before {
    animation-delay: 300ms;
}

.replay {
    position: absolute;
    top: 10px;
    right: 12px;
    display: flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    color: white;
}

.replay svg {
    width: 14px;
    height: 14px;
}

@keyframes ripple {
    from {
        transform: scale(0.3);
    }
    to {
        transform: scale(1.5);
        opacity: 0;
    }
}

@keyframes fade {
    to {
        opacity: 0;
    }
}
</style>

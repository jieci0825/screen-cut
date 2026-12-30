import { computed, ref, watch } from 'vue'
import { Keyboard, Mic, MousePointer2, Volume2 } from 'lucide-vue-next'

import type { Ref } from 'vue'
import type { Catalog } from '../bridge'

/** 沿用原录制页保存的四项开关，不用平台限制覆盖用户的选择。 */
function useSwitch(name: string, initial: boolean) {
    // 存储不可用时仍可在当前面板调整本次选项。
    const key = 'screen-cut:recording:' + name
    const enabled = ref(initial)
    try {
        const saved = localStorage.getItem(key)
        if (saved === 'true' || saved === 'false') enabled.value = saved === 'true'
    } catch {
        // 没有可用偏好时使用首次启动的默认值。
    }
    watch(enabled, (value) => {
        try {
            localStorage.setItem(key, String(value))
        } catch {
            // 保存失败不影响本次录制。
        }
    })
    return enabled
}

/** 根据平台能力生成三种录制模式共用的开关状态和提交选项。 */
export function useCaptureOptions(catalog: Ref<Catalog | undefined>) {
    // 兼容已有的反向 hideCursor 存储键，系统不支持隐藏时固定录制指针。
    const hideCursor = useSwitch('hideCursor', false)
    const showKeys = useSwitch('showKeys', false)
    const systemAudio = useSwitch('systemAudio', true)
    const microphone = useSwitch('microphone', false)
    const options = computed(() => ({
        hideCursor: !!catalog.value?.canHideCursor && hideCursor.value,
        showKeys: showKeys.value,
        systemAudio: !!catalog.value?.supportsAudio && systemAudio.value,
        microphone: !!catalog.value?.supportsAudio && microphone.value,
    }))

    // 未支持的功能保留占位和原因，不会向宿主发送启用请求。
    const switches = computed(() => {
        const audioIssue = catalog.value?.supportsAudio ? '' : '当前平台暂不支持录制声音'
        return [
            {
                icon: Mic,
                label: '麦克风',
                checked: options.value.microphone,
                unavailable: audioIssue,
                toggle: () => (microphone.value = !microphone.value),
            },
            {
                icon: Volume2,
                label: '系统声音',
                hint: options.value.microphone
                    ? '会录入其他应用的声音。建议戴耳机，减少回声。'
                    : '会录入其他应用的声音。',
                checked: options.value.systemAudio,
                unavailable: audioIssue,
                toggle: () => (systemAudio.value = !systemAudio.value),
            },
            {
                icon: MousePointer2,
                label: '录制鼠标光标',
                hint: '关闭后不录制鼠标指针和点击效果。',
                checked: !options.value.hideCursor,
                unavailable: catalog.value?.canHideCursor ? '' : '当前系统无法隐藏或放大指针',
                toggle: () => (hideCursor.value = !hideCursor.value),
            },
            {
                icon: Keyboard,
                label: '显示按键',
                hint: '按键会按偏好设置显示在视频中，请避免输入密码等敏感信息。',
                checked: options.value.showKeys,
                toggle: () => (showKeys.value = !showKeys.value),
            },
        ]
    })
    return {
        options,
        switches,
    }
}

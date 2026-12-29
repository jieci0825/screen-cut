import { onMounted, onUnmounted, ref, shallowRef } from 'vue'

import { desktopApi, events } from '../bridge'
import { errorMessage } from '../format'

import type { RecordingSnapshot } from '../bridge'

/** 同步宿主的录制状态，关闭窗口只解除订阅。 */
export function useRecording() {
    const view = shallowRef<RecordingSnapshot>()
    const issue = ref('')
    let unsubscribe: (() => void) | undefined

    /** 忽略迟到的初始化响应和旧进度。 */
    function accept(next: RecordingSnapshot) {
        // 序号跨会话递增，新录制时也无需重置。
        if (!view.value || next.sequence > view.value.sequence) {
            view.value = next
        }
    }

    /** 从宿主恢复当前状态和可预览的原片。 */
    async function connect() {
        // 先订阅再读取，避免遗漏两者之间结束的录制。
        issue.value = ''
        try {
            unsubscribe ??= events.recordingChanged.on(accept)
            accept(await desktopApi.recording())
        } catch (error) {
            issue.value = errorMessage(error)
        }
    }

    onMounted(connect)
    onUnmounted(() => unsubscribe?.())

    return {
        view,
        issue,
        connect,
    }
}

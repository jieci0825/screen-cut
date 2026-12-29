import { onMounted, onUnmounted, ref, shallowRef } from 'vue'

import { desktopApi, events } from '../bridge'
import { errorMessage } from '../format'

import type { RecordingSnapshot, StartOptions } from '../bridge'

/** 每个主窗口只订阅一次录制会话，页面离开时只解除订阅。 */
export function useRecording() {
    const view = shallowRef<RecordingSnapshot>()
    const issue = ref('')
    const pending = ref(false)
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

    /** 序列化本窗口的按钮请求，所有状态仍以宿主确认为准。 */
    async function control(command: StartOptions | 'stop') {
        // 等待期间禁止双击，收尾由宿主与关窗流程共用。
        const current = view.value
        if (pending.value || !current) return
        pending.value = true
        issue.value = ''
        try {
            if (command === 'stop') {
                await desktopApi.stop(current.sessionId)
            } else {
                accept(await desktopApi.start(command))
            }
        } catch (error) {
            issue.value = errorMessage(error)
        } finally {
            pending.value = false
        }
    }

    onMounted(connect)
    onUnmounted(() => unsubscribe?.())

    return {
        view,
        issue,
        pending,
        connect,
        control,
    }
}

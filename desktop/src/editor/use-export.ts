import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue'

import { desktopApi, events } from '../bridge'
import { errorMessage } from '../format'

import type { ClipRange, JobSnapshot } from '../bridge'

/** 订阅当前原片的导出结果，重载后仍能取消正在运行的任务。 */
export function useExport(projectId: string) {
    const job = shallowRef<JobSnapshot>()
    const pending = ref(false)
    const issue = ref('')
    const running = computed(() => job.value?.state === 'running')
    let unsubscribe: (() => void) | undefined

    /** 只展示本工程最新的任务状态。 */
    function accept(next: JobSnapshot) {
        // 导出结束事件可能比启动请求的响应更早到达。
        if (next.projectId === projectId && next.sequence > (job.value?.sequence ?? -1)) {
            job.value = next
        }
    }

    /** 读取提交瞬间的选区副本，打开系统目录选择器。 */
    async function save(selection: ClipRange) {
        // 取消目录选择时保留上次成品和当前选区。
        if (pending.value || running.value) return
        pending.value = true
        issue.value = ''
        try {
            const next = await desktopApi.exportClip(projectId, { ...selection })
            if (next) accept(next)
        } catch (error) {
            issue.value = errorMessage(error)
        } finally {
            pending.value = false
        }
    }

    /** 取消当前编码，等待宿主清理临时文件。 */
    async function cancel() {
        // 不允许重复发送取消请求。
        if (!job.value || pending.value || !running.value) return
        pending.value = true
        try {
            await desktopApi.cancelExport(job.value.jobId)
        } catch (error) {
            issue.value = errorMessage(error)
        } finally {
            pending.value = false
        }
    }

    onMounted(async () => {
        // 先安装监听器，再读取已有任务。
        try {
            unsubscribe = events.exportChanged.on(accept)
            accept(await desktopApi.exportStatus())
        } catch (error) {
            issue.value = errorMessage(error)
        }
    })
    onUnmounted(() => unsubscribe?.())

    return {
        job,
        pending,
        running,
        issue,
        save,
        cancel,
    }
}

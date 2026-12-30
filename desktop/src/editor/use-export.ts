import { computed, onMounted, onUnmounted, ref, shallowRef } from 'vue'

import { desktopApi, events } from '../bridge'
import { errorMessage } from '../format'

import type { ClipRange, JobSnapshot } from '../bridge'

interface ClipRequest {
    jobId: string
    clips: ClipRange[]
}

/** 订阅当前原片的导出结果，重载后仍能取消正在运行的任务。 */
export function useExport(projectId: string) {
    const job = shallowRef<JobSnapshot>()
    const request = shallowRef<ClipRequest>()
    const pending = ref(false)
    const issue = ref('')
    const running = computed(() => job.value?.state === 'running')
    const completed = computed(() => {
        // 完成事件可能先于启动响应到达，只有本窗口提交的同一任务才能触发确认。
        if (job.value?.state === 'completed' && job.value.jobId === request.value?.jobId) return request.value.clips
    })
    let unsubscribe: (() => void) | undefined

    /** 只展示本工程最新的任务状态。 */
    function accept(next: JobSnapshot) {
        // 较晚到达的启动响应不能覆盖已完成的任务。
        if (next.projectId === projectId && next.sequence > (job.value?.sequence ?? -1)) {
            job.value = next
        }
    }

    /** 将本次选中的所有片段作为一个任务提交。 */
    async function save(clips: ClipRange[]) {
        // 在检查磁盘空间和编码期间只允许提交一次。
        if (pending.value || running.value) return
        pending.value = true
        issue.value = ''
        try {
            const next = await desktopApi.exportClips(projectId, clips)
            if (!next) return
            request.value = {
                jobId: next.jobId,
                clips,
            }
            accept(next)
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
        completed,
        pending,
        running,
        issue,
        save,
        cancel,
    }
}

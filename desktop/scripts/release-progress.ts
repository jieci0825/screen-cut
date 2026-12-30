import { styleText } from 'node:util'

import type { InspectColor } from 'node:util'

const SPINNER = '⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏'
const terminal = process.stdout.isTTY && process.env.TERM !== 'dumb'
const intervalMs = terminal ? 125 : 10_000

/** 只在支持颜色的交互终端中突出显示上传状态。 */
function style(color: InspectColor, text: string) {
    // 尊重用户的无色设置，重定向到文件时保留纯文本。
    return terminal && !process.env.NO_COLOR ? styleText(color, text) : text
}

/** 文件大小和每秒传输量使用相同的单位。 */
function formatBytes(bytes: number) {
    // 小清单和低速上传也要能看清具体数值。
    if (bytes < 1024) return `${Math.round(bytes)} B`
    if (bytes < 1024 ** 2) return `${(bytes / 1024).toFixed(1)} KiB`
    return `${(bytes / 1024 ** 2).toFixed(1)} MiB`
}

/** 将剩余传输时间显示为分和秒，没有速度样本时显示占位符。 */
function formatEta(remaining: number, speed: number) {
    // 不足一秒向上取整，避免上传途中显示还剩零秒。
    if (!speed) return '--:--'
    const seconds = Math.ceil(remaining / speed)
    const minutes = String(Math.floor(seconds / 60)).padStart(2, '0')
    return `${minutes}:${String(seconds % 60).padStart(2, '0')}`
}

/** 区分正在发送、等待 GitHub 确认和校验通过三种状态。 */
function formatProgress(sent: number, total: number, speed: number, verified = false) {
    // 文件发完后停止倒计时，收到正确的校验值后才展示成功标记。
    const columns = process.stdout.columns || 80
    const ratio = sent / total
    const percent = `${Math.floor(ratio * 100)}%`
    const size = verified ? formatBytes(total) : `${formatBytes(sent)} / ${formatBytes(total)}`
    const rate = `${formatBytes(speed)}/s`
    let status: string
    if (verified) {
        status = `平均 ${rate}  ${style('green', '校验通过')}`
    } else if (sent === total) {
        status = style('yellow', '等待 GitHub 确认…')
    } else {
        // 固定速度栏宽度，网速位数变化时倒计时仍保持对齐。
        const eta = style('yellow', formatEta(total - sent, speed))
        if (terminal && columns < 36) return `${style('cyan', percent)}  ${rate}  ${eta}`
        const speedText = terminal ? rate.padStart(11) : rate
        status = `${style('bold', speedText)}  剩余 ${eta}`
    }
    if (!terminal) return `  ${percent} · ${size} · ${status}`

    // 窄窗口依次省去大小和进度条，给百分比、速度和剩余时间留足位置。
    const showSize = columns >= 76
    const width = Math.min(32, columns - (showSize ? 62 : 39))
    const color = verified ? 'green' : sent === total ? 'yellow' : 'cyan'
    const icon = verified ? '✓' : SPINNER[Math.floor(performance.now() / intervalMs) % SPINNER.length]!
    const parts = [style(color, icon)]
    if (width >= 8) {
        const filled = Math.floor(ratio * width)
        parts.push(style(color, '━'.repeat(filled)) + style('dim', '─'.repeat(width - filled)))
    }
    parts.push(style(color, percent.padStart(4)))
    if (showSize) parts.push(style('dim', verified ? size : size.padStart(21)))
    parts.push(status)
    return parts.join('  ')
}

/** 将文件名单独放在进度条上方，避免刷新时长文件名引起换行。 */
export function printUploadStart(name: string) {
    // 用空行分隔连续上传的多个附件。
    if (terminal) console.log(`\n${style('cyan', '↑ 正在上传')}  ${style('bold', name)}`)
    else console.log(`正在上传 ${name}`)
}

/** 保留校验通过的进度条和整个附件的平均上传速度。 */
export function printUploadComplete(size: number, elapsedMs: number) {
    // 总耗时包含 GitHub 确认附件的时间。
    console.log(formatProgress(size, size, (size * 1000) / elapsedMs, true))
}

/** 跟踪当前附件的上传流，按最近几秒的传输速度估算剩余时间。 */
export function trackUpload(file: Blob) {
    // 按 fetch 消费的文件块计数，保持原始字节和顺序。
    const total = file.size
    if (!total) throw new Error('待上传的附件不存在或为空。')
    let sent = 0
    const body = file.stream().pipeThrough(
        new TransformStream<Uint8Array, Uint8Array>({
            /** 每个文件块只计入一次。 */
            transform(chunk, controller) {
                sent += chunk.byteLength
                controller.enqueue(chunk)
            },
        }),
    )

    // 立即显示初始状态，按最近五秒的平均速度平滑进度条旁的读数。
    if (terminal) process.stdout.write(formatProgress(0, total, 0))
    const sampleCount = Math.ceil(5000 / intervalMs)
    const samples = [
        {
            time: performance.now(),
            bytes: 0,
        },
    ]
    const timer = setInterval(() => {
        // 日志模式的采样间隔超过五秒，使用相邻两次输出计算速度。
        const now = performance.now()
        const first = samples[0]!
        const speed = ((sent - first.bytes) * 1000) / (now - first.time)
        samples.push({
            time: now,
            bytes: sent,
        })
        if (samples.length > sampleCount) samples.shift()

        // 动态进度始终在同一行绘制，日志只追加低频快照。
        const line = formatProgress(sent, total, speed)
        if (terminal) process.stdout.write(`\r\x1b[K${line}`)
        else console.log(line)
    }, intervalMs)

    return {
        body,
        /** 请求结束时停止刷新，给校验结果或错误提示留出位置。 */
        stop() {
            // 输出到日志时不写终端控制字符。
            clearInterval(timer)
            if (terminal) process.stdout.write('\r\x1b[K')
        },
    }
}

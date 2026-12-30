import { RESOLUTION_OPTIONS } from './recording-options'

import type { Original } from './bridge'

/** 将媒体微秒转换为播放器和偏好设置共用的时间文本。 */
export function formatTime(us: number, precise = false) {
    // 分钟可超过 59，毫秒只用于需要对齐切点的编辑器。
    const ms = Math.floor(us / 1000)
    const minutes = String(Math.floor(ms / 60_000)).padStart(2, '0')
    const seconds = String(Math.floor(ms / 1000) % 60).padStart(2, '0')
    const fraction = precise ? '.' + String(ms % 1000).padStart(3, '0') : ''
    return `${minutes}:${seconds}${fraction}`
}

/** 按文件管理器常用的十进制单位显示体积。 */
export function formatSize(bytes: number) {
    // 较短的录屏也要显示实际写入量。
    return bytes < 1_000_000 ? Math.round(bytes / 1000) + ' KB' : (bytes / 1_000_000).toFixed(2) + ' MB'
}

/** 剪辑窗口和上次录屏使用同一份原片信息。 */
export function formatRecordingInfo(original: Original) {
    // 只显示录制时选择的画质，未记录档位的旧原片保留时长和大小。
    const quality = RESOLUTION_OPTIONS[original.resolution]
    return [quality, formatTime(original.durationUs), formatSize(original.bytes)].filter(Boolean).join(' · ')
}

/** 保留宿主或系统提供的具体失败原因。 */
export function errorMessage(error: unknown) {
    // MyGo 调用异常带有可直接显示的 message。
    return error instanceof Error ? error.message : String(error)
}

/** 把来源尺寸换算为像素，预选面板和选区标注沿用相同口径。 */
export function formatDimensions(bounds: { width: number; height: number }, scale: number) {
    // 在原始范围上乘缩放倍率，实际输出仍受编码器上限约束。
    return Math.round(bounds.width * scale) + ' × ' + Math.round(bounds.height * scale)
}

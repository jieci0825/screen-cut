import type { Catalog, Region } from './bridge'

// 选项键对应宿主保存的值，面板和偏好设置只在显示时使用中文标签。
export const COUNTDOWN_OPTIONS = {
    0: '关闭',
    3: '3 秒',
    5: '5 秒',
    10: '10 秒',
}

export const FRAME_RATE_OPTIONS = {
    30: '30 FPS',
    60: '60 FPS',
}

export const RESOLUTION_OPTIONS: Record<string, string> = {
    '720p': '标清',
    '1080p': '高清',
    '1440p': '超清',
    original: '原画',
}

export const RESOLUTION_HINTS: Record<string, string> = {
    '720p': '文件较小，方便快速分享。',
    '1080p': '兼顾清晰度和文件大小。',
    '1440p': '保留更多文字和画面细节。',
    original: '按原尺寸录制，文件通常较大。',
}

/** 估算原生端裁剪后的编码尺寸，窗口在开录前改变大小时以实际帧为准。 */
export function estimateOutput(
    bounds: Pick<Region, 'width' | 'height'>,
    scale: number,
    resolution: string,
    catalog: Catalog,
) {
    // 先把屏幕逻辑坐标换算为像素，横竖屏共用同一套长短边限制。
    let width = bounds.width * scale
    let height = bounds.height * scale
    const long = Math.max(width, height)
    const short = Math.min(width, height)
    let ratio = 1
    if (resolution === '720p') ratio = Math.min(1, 1280 / long, 720 / short)
    if (resolution === '1080p') ratio = Math.min(1, 1920 / long, 1080 / short)
    if (resolution === '1440p') ratio = Math.min(1, 2560 / long, 1440 / short)

    // 与原生端一样，原尺寸向上补齐、缩小后向下对齐，再用实际编码尺寸校验上限。
    if (ratio === 1) {
        width = Math.ceil(width / 2) * 2
        height = Math.ceil(height / 2) * 2
    } else {
        width = Math.max(2, Math.floor((width * ratio + 1e-7) / 2) * 2)
        height = Math.max(2, Math.floor((height * ratio + 1e-7) / 2) * 2)
    }
    return {
        width,
        height,
        exceedsLimit: Math.max(width, height) > catalog.maxEdge || width * height > catalog.maxPixels,
    }
}

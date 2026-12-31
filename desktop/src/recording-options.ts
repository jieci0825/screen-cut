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

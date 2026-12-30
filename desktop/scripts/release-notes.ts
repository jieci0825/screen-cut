const STABLE_VERSION = /^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)$/

/** 正式发布只接受比当前版本更高的三段式版本号。 */
export function isNewVersion(version: string, current: string) {
    // 按数字比较，保证 0.1.10 排在 0.1.9 之后。
    if (!STABLE_VERSION.test(version) || !STABLE_VERSION.test(current)) return false
    return version.localeCompare(current, 'en', {
        numeric: true,
    }) > 0
}

/** 只检查日志最上方的版本章节，避免把历史说明当成本次更新。 */
export function readReleaseNotes(markdown: string, current: string, resume: boolean) {
    // 与 MyGo 一样忽略代码围栏中的标题，正文保留原始 Markdown。
    const headings: RegExpExecArray[] = []
    let fence = ''
    for (const match of markdown.matchAll(/^(?: {0,3}(`{3,}|~{3,}).*|## +(.+))$/gm)) {
        if (fence) {
            if (match[0].trim().startsWith(fence) && match[0].trim() === match[1]) fence = ''
        } else if (match[1]) {
            fence = match[1]
        } else {
            headings.push(match)
            if (headings.length === 2) break
        }
    }

    // 可以先写「未发布」，也可以提前写好明确的版本号。
    const first = headings[0]
    if (!first) return
    const label = first[2]!.trim().split(/\s+/)[0]!.replace(/^\[|\]$/g, '')
    const pending = /^(未发布|unreleased)$/i.test(label)
    const version = pending ? '' : label.replace(/^v/, '')
    if (resume ? version !== current : !pending && !isNewVersion(version, current)) return

    // 空列表、注释、子标题和占位词都不能单独作为面向用户的更新说明。
    const end = first.index + first[0].length
    const notes = markdown.slice(end, headings[1]?.index).replaceAll('\r\n', '\n').trim()
    const content = notes
        .replace(/<!--[\s\S]*?-->/g, '')
        .replace(/^\s*#{1,6}\s+.*$/gm, '')
        .replace(/^\s*(?:[-*+]|\d+[.)])\s*/gm, '')
        .replace(/^\s*(?:todo|tbd|fixme|待补充|待填写|待更新)[\s.。…:：]*$/gim, '')
    if (!/[\p{L}\p{N}]/u.test(content)) return

    return {
        notes,
        version,
        /** 为待发布的章节填入确认后的版本号。 */
        forVersion(next: string) {
            // 保留手写正文、历史记录和原有的换行格式。
            if (!pending) return markdown
            return markdown.slice(0, first.index) + '## ' + next + markdown.slice(end)
        },
    }
}

import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { openAsBlob, readFileSync } from 'node:fs'

import { isNewVersion } from './release-notes'
import { printUploadComplete, printUploadStart, trackUpload } from './release-progress'

export const REPOSITORY = 'jieci0825/screen-cut'
export const OUTPUT = 'build/darwin-arm64'
const TAP = 'jieci0825/homebrew-tap'
const CASK = `${TAP}/contents/Casks/screen-cut.rb`
const RELEASES = `${REPOSITORY}/releases`

interface Asset {
    name: string
    digest: string
    state: string
}

interface Release {
    id: number
    tag_name: string
    target_commitish: string
    body: string
    draft: boolean
    prerelease: boolean
    assets: Asset[]
}

interface Cask {
    sha: string
    content: string
}

let token: string | undefined

/** 按需使用环境变量或本机 GitHub CLI 的登录凭据，凭据不会写入项目。 */
function githubToken() {
    // 发布者可直接使用限于两个仓库的令牌，也可通过 gh 登录。
    const fromEnv = process.env.GH_TOKEN || process.env.GITHUB_TOKEN
    if (fromEnv) return fromEnv.trim()
    const login = spawnSync('gh', ['auth', 'token', '--hostname', 'github.com'], {
        encoding: 'utf8',
    })
    if (login.status !== 0 || !login.stdout.trim()) {
        throw new Error('请先用 gh auth login 登录 GitHub，或设置有两个仓库内容读写权限的 GH_TOKEN。')
    }
    return login.stdout.trim()
}

/** 向 GitHub 发送仓库请求，附件按原始字节上传，其他请求使用 JSON。 */
async function github<T>(path: string, method = 'GET', data?: Record<string, unknown> | Blob): Promise<T> {
    // 认证信息只发往固定的 GitHub 主机，不跟随外部重定向。
    token ??= githubToken()
    const binary = data instanceof Blob
    const host = binary ? 'uploads.github.com' : 'api.github.com'
    const headers = new Headers({
        'Authorization': `Bearer ${token}`,
        'Accept': 'application/vnd.github+json',
        'Content-Type': binary ? 'application/octet-stream' : 'application/json',
        'User-Agent': 'screen-cut-release',
    })

    // 流式请求显式提供附件长度，普通 API 请求仍由 fetch 计算长度。
    if (binary) headers.set('Content-Length', String(data.size))
    const upload = binary ? trackUpload(data) : undefined
    const response = await fetch(`https://${host}/repos/${path}`, {
        method,
        headers,
        body: upload?.body ?? JSON.stringify(data),
        redirect: 'error',
    }).finally(upload?.stop)

    // 发生错误时只输出接口和服务端的提示，避免泄露请求头。
    if (!response.ok) {
        const error = await response.text()
        throw new Error(`GitHub ${method} ${path} 返回 ${response.status}。${error.slice(0, 350)}`)
    }
    return (await response.json()) as T
}

/** 只修改 Cask 的版本和校验值，已有下载模板、依赖和安装提示都保留。 */
async function prepareCask(version: string) {
    // 检查下载模板和两个唯一字段，防止错误替换或覆盖更高版本。
    const cask = await github<Cask>(`${CASK}?ref=main`)
    const text = Buffer.from(cask.content, 'base64').toString('utf8')
    const versions = [...text.matchAll(/^ +version "([^"]+)"$/gm)]
    const hashes = [...text.matchAll(/^ +sha256 "([a-f0-9]{64})"$/gm)]
    const template = `https://github.com/${REPOSITORY}/releases/download/v#{version}/screen-cut-#{version}-arm64.dmg`
    if (!cask.sha || !text.includes(`url "${template}"`) || versions.length !== 1 || hashes.length !== 1) {
        throw new Error('远程 Cask 的下载模板或字段已变化，请检查 Casks/screen-cut.rb。')
    }
    const old = versions[0]![1]!
    if (old !== version && !isNewVersion(version, old)) {
        throw new Error(`不能将 Cask 从 ${old} 降级到 ${version}。`)
    }

    /** 线上附件就绪后才向 Tap 提交，检查原文件 SHA 以保留远程并发修改。 */
    return async function publishCask(sha256: string) {
        // 续传时跳过已同步的版本，不重复创建 Git 提交。
        const updated = text
            .replace(versions[0]![0], `  version "${version}"`)
            .replace(hashes[0]![0], `  sha256 "${sha256}"`)
        if (updated === text) return
        await github(CASK, 'PUT', {
            message: `chore: 更新 Screen Cut 至 ${version}`,
            branch: 'main',
            sha: cask.sha,
            content: Buffer.from(updated).toString('base64'),
        })
    }
}

/** 在写文件或打包前核对两个仓库的权限、版本和可恢复的草稿。 */
export async function preparePublication(version: string, resume: boolean, head: string) {
    // 先确认目标仓库归属和写入权限，避免打包后才发现账号不对。
    for (const repo of [REPOSITORY, TAP]) {
        const info = await github<{
            permissions: {
                push: boolean
            }
        }>(repo)
        if (!info.permissions?.push) throw new Error(`当前 GitHub 账号没有 ${repo} 的推送权限。`)
    }

    // 只有同一发布提交可以续传。已经发布的附件永远不替换。
    const tag = `v${version}`
    const latest = await github<Release>(`${RELEASES}/latest`)
    const releases = await github<Release[]>(`${RELEASES}?per_page=100`)
    const existing = releases.find(release => release.tag_name === tag)
    if (existing && (!resume || existing.target_commitish !== head || existing.prerelease)) {
        throw new Error(`GitHub 已有其他 ${tag} 发布或草稿，请先检查。`)
    }
    if (latest.id !== existing?.id && !isNewVersion(version, latest.tag_name.replace(/^v/, ''))) {
        throw new Error(`发布版本必须高于线上最新版本 ${latest.tag_name}。`)
    }

    // 先检查 Cask 模板，避免 GitHub 正式发布之后才发现无法同步安装配置。
    return {
        existing,
        publishCask: await prepareCask(version),
    }
}

/** 计算上传文件的 SHA256，Homebrew 使用 DMG 的校验值。 */
export function fileDigest(path: string) {
    // 与 GitHub 返回的附件 digest 使用相同格式。
    return 'sha256:' + createHash('sha256').update(readFileSync(path)).digest('hex')
}

/** 先上传到草稿，三个附件全部校验成功后才对用户发布并同步 Homebrew。 */
export async function publish(
    plan: Awaited<ReturnType<typeof preparePublication>>,
    version: string,
    notes: string,
    commit: string,
    files: Record<string, string>,
) {
    // 把标签明确绑定到本次构建对应的提交，避免 main 后续变化影响发布。
    const tag = `v${version}`
    const release = plan.existing ?? (await github<Release>(RELEASES, 'POST', {
        tag_name: tag,
        target_commitish: commit,
        name: `Screen Cut ${tag}`,
        body: notes,
        draft: true,
        prerelease: false,
    }))

    // 续传时跳过已校验的文件。发现同名不同内容的附件时停止，保留原文件。
    const endpoint = `${RELEASES}/${release.id}`
    for (const [name, digest] of Object.entries(files)) {
        let asset = release.assets.find(item => item.name === name)
        const file = !asset && release.draft ? await openAsBlob(`${OUTPUT}/${name}`) : undefined
        const started = performance.now()
        if (file) {
            printUploadStart(name)
            asset = await github<Asset>(`${endpoint}/assets?name=${encodeURIComponent(name)}`, 'POST', file)
        }
        if (asset?.state !== 'uploaded' || asset.digest !== digest) {
            throw new Error(`${tag} 的附件 ${name} 不完整或校验失败，已停止发布，请检查 GitHub Release。`)
        }

        // 只有本次实际上传且通过校验的附件才显示平均速度。
        if (file) printUploadComplete(file.size, performance.now() - started)
    }

    // 公开前再次核对完整草稿，避免上传期间被其他编辑改动。
    if (release.draft) {
        const draft = await github<Release>(endpoint)
        if (
            !draft.draft ||
            draft.prerelease ||
            draft.tag_name !== tag ||
            draft.target_commitish !== commit ||
            draft.body?.replaceAll('\r\n', '\n').trim() !== notes ||
            draft.assets.length !== Object.keys(files).length ||
            draft.assets.some(asset => asset.state !== 'uploaded' || files[asset.name] !== asset.digest)
        ) {
            throw new Error('GitHub 草稿与本次发布的提交、说明或附件不一致，请先检查草稿。')
        }
        await github(endpoint, 'PATCH', {
            draft: false,
            make_latest: 'true',
        })
    }

    // 确认 latest 指向新版本后，才允许 Homebrew 下载这个 DMG。
    const latest = await github<Release>(`${RELEASES}/latest`)
    if (latest.id !== release.id || latest.tag_name !== tag) {
        throw new Error(`GitHub 最新正式版尚未指向 ${tag}。`)
    }
    console.log(`已发布 https://github.com/${REPOSITORY}/releases/tag/${tag}`)

    // 直接提交到 Tap 的 main 分支，无需依赖某台机器的 Tap 本地路径。
    const hash = files[`screen-cut-${version}-arm64.dmg`]!.slice('sha256:'.length)
    await plan.publishCask(hash)
    console.log(`已同步 ${TAP}，DMG SHA256 为 ${hash}`)
}

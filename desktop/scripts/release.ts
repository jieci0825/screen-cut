import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, statSync, unlinkSync, writeFileSync } from 'node:fs'
import { createInterface } from 'node:readline/promises'

import config from '../mygo.config'
import pkg from '../package.json' with { type: 'json' }
import { fileDigest, OUTPUT, preparePublication, publish, REPOSITORY } from './release-github'
import { isNewVersion, readReleaseNotes } from './release-notes'
import { checkSigningIdentity, verifyReleaseSignatures } from './release-signing'

const CHANGELOG = 'CHANGELOG.md'
const PACKAGE = 'package.json'
const RECEIPT = 'build/release.json'
const RELEASE_PATHS = ['desktop/package.json', 'desktop/CHANGELOG.md']

interface Receipt {
    commit: string
    files: Record<string, string>
}

/** 从主仓库根目录执行 Git，所有参数按原样传递给进程。 */
function git(...args: string[]) {
    // 保留 status 第一列的空格，用它区分暂存区和工作区。
    return execFileSync('git', ['-C', '..', ...args], {
        encoding: 'utf8',
        stdio: ['inherit', 'pipe', 'inherit'],
    }).trimEnd()
}

/** 只把明确的 y 或 yes 当作同意，回车默认取消。 */
async function ask(question: string) {
    // 每次询问单独占用终端，结束后把输入交还给 bumpp。
    const terminal = createInterface({
        input: process.stdin,
        output: process.stdout,
    })
    try {
        const answer = await terminal.question(`${question} [y/N] `)
        return /^(y|yes)$/i.test(answer.trim())
    } finally {
        terminal.close()
    }
}

/** 只使用 bumpp 的交互菜单，不让它提前写文件、提交、打标签或推送。 */
async function chooseVersion(expected: string) {
    // 指定了日志版本时，在菜单中优先展示它。
    const { versionBumpInfo } = await import('bumpp')
    const choice = await versionBumpInfo({
        release: 'prompt',
        currentVersion: pkg.version,
        customVersion: () => expected,
    })
    const version = choice.state.newVersion
    if (!isNewVersion(version, pkg.version)) {
        throw new Error(`请选择高于 ${pkg.version} 的正式版本，格式为 X.Y.Z。`)
    }
    if (expected && expected !== version) {
        throw new Error(`日志标题是 ${expected}，与选择的 ${version} 不一致，请核对后重试。`)
    }
    return version
}

/** 确认构建所用的源码都已提交，不把用户的其他文件带进发布提交。 */
function checkWorkspace(allowed: string[]) {
    // 允许用户手写的日志，其他改动可能导致发布包与标签中的源码不同。
    const status = git('status', '--porcelain', '--untracked-files=all')
    for (const line of status.split('\n')) {
        if (line && (!allowed.includes(line.slice(3)) || ![' M', 'M '].includes(line.slice(0, 2)))) {
            throw new Error(`请先处理未提交的代码或部分暂存的文件，再发布。\n${status}`)
        }
    }
}

/** 对照发布仓库、主分支和远程标签，避免向错误的仓库发布或重复发布。 */
function checkSource(tag: string, head: string, resume: boolean) {
    // 只允许本项目的主分支以普通快进方式推送。
    const remote = git('remote', 'get-url', '--push', '--all', 'origin')
    if (![`https://github.com/${REPOSITORY}`, `git@github.com:${REPOSITORY}`].includes(remote.replace(/\.git$/, ''))) {
        throw new Error(`请确认 origin 的推送地址指向 ${REPOSITORY}。`)
    }
    if (git('branch', '--show-current') !== 'main') throw new Error('请在 main 分支发布。')
    checkWorkspace(resume ? [] : ['desktop/CHANGELOG.md'])

    // 检查可能尚未拉取的提交和标签，推送时仍由 Git 拒绝并发冲突。
    const refs = git('ls-remote', remote, 'refs/heads/main', `refs/tags/${tag}`)
    const main = refs.match(/^(\w+)\s+refs\/heads\/main$/m)?.[1]
    if (!main || (main !== head && git('merge-base', main, head) !== main)) {
        throw new Error('远程 main 已变化，请先同步主分支。')
    }
    const tagged = refs.match(/^(\w+)\s+refs\/tags\//m)?.[1]
    if ((tagged && (!resume || tagged !== head)) || (!resume && git('tag', '--list', tag))) {
        throw new Error(`标签 ${tag} 已存在，请检查版本号。`)
    }

    // 让发布者在确认前看到会随本次版本一起推送的本地提交。
    if (main !== head) {
        console.log(`待推送的本地提交\n${git('log', '--oneline', `${main}..${head}`)}\n`)
    }
}

/** 验证正式包、签名更新归档和清单来自本次构建，记录全部附件的校验值。 */
function checkArtifacts(version: string, notes: string, previous?: Receipt) {
    // 清单文件名跨版本不变，必须同时核对版本、下载地址、正文和归档大小。
    const dmg = `screen-cut-${version}-arm64.dmg`
    const archive = `screen-cut-${version}-darwin-arm64.tar.gz`
    const manifest = 'update-darwin-arm64.json'
    const update = JSON.parse(readFileSync(`${OUTPUT}/${manifest}`, 'utf8'))
    const url = `https://github.com/${REPOSITORY}/releases/download/v${version}/${archive}`
    if (
        update.version !== version ||
        update.url !== url ||
        update.notes !== notes ||
        !update.signature ||
        !update.signature2 ||
        !update.size ||
        update.size !== statSync(`${OUTPUT}/${archive}`).size ||
        !statSync(`${OUTPUT}/${dmg}`).size
    ) {
        throw new Error('更新清单与本次发布不一致，或缺少签名及有效附件。')
    }

    // 上传清单放在最后，Homebrew 仅使用 DMG 的 SHA256。
    const files = {
        [dmg]: fileDigest(`${OUTPUT}/${dmg}`),
        [archive]: fileDigest(`${OUTPUT}/${archive}`),
        [manifest]: fileDigest(`${OUTPUT}/${manifest}`),
    }

    // 续传先比对原始附件，再打开两个包检查实际交付的应用，全程无需重新签名。
    if (previous && JSON.stringify(previous.files) !== JSON.stringify(files)) {
        throw new Error('安装包或更新清单已经变化，无法继续原来的发布。')
    }
    verifyReleaseSignatures(`${OUTPUT}/${dmg}`, `${OUTPUT}/${archive}`)
    return files
}

/** 在本地构建并提交版本变更。构建失败时还原本次写入，不覆盖并发编辑。 */
function buildRelease(version: string, notes: string, original: string, changelog: string, head: string): Receipt {
    // 复用日常 build，给 MyGo 的版本和日志与将要提交的文件完全一致。
    const before = readFileSync(PACKAGE, 'utf8')
    const manifest = JSON.parse(before)
    if (manifest.version !== pkg.version) throw new Error('应用版本已变化，请重新执行发布命令。')
    manifest.version = version
    const after = JSON.stringify(manifest, null, 4) + '\n'
    const staged = git('diff', '--cached', '--name-only')
    let added = false
    let committed = false
    try {
        writeFileSync(PACKAGE, after)
        if (changelog !== original) writeFileSync(CHANGELOG, changelog)
        console.log(`正在构建 Screen Cut ${version}…`)
        execFileSync('bun', ['run', 'build'], {
            env: {
                ...process.env,
                SCREEN_CUT_RELEASE: '1',
            },
            stdio: 'inherit',
        })
        const files = checkArtifacts(version, notes)

        // 如果构建期间切换了分支或修改了文件，绝不替用户提交这些更改。
        if (
            git('rev-parse', 'HEAD') !== head ||
            git('branch', '--show-current') !== 'main' ||
            readFileSync(PACKAGE, 'utf8') !== after ||
            readFileSync(CHANGELOG, 'utf8') !== changelog
        ) {
            throw new Error('构建期间源码或发布信息发生了变化，请核对后重试。')
        }
        git('diff', '--check', 'HEAD', '--', ...RELEASE_PATHS)
        if (git('diff', '--cached', '--name-only') !== staged) throw new Error('构建期间暂存区发生了变化。')
        git('add', '--', ...RELEASE_PATHS)
        added = true
        checkWorkspace(RELEASE_PATHS)
        git('diff', '--cached', '--check')
        git('commit', '-m', `chore(release): 发布 Screen Cut v${version}`)
        committed = true

        // 网络中断后可以复用同一批已签名的产物，不需要再升级一次版本号。
        const receipt = {
            commit: git('rev-parse', 'HEAD'),
            files,
        }
        writeFileSync(RECEIPT, JSON.stringify(receipt))
        return receipt
    } finally {
        // 只有仍属于本次操作的文件才还原，保留用户原本写好的未发布说明。
        if (!committed && git('rev-parse', 'HEAD') === head) {
            if (existsSync(PACKAGE) && readFileSync(PACKAGE, 'utf8') === after) writeFileSync(PACKAGE, before)
            if (changelog !== original && existsSync(CHANGELOG) && readFileSync(CHANGELOG, 'utf8') === changelog) {
                writeFileSync(CHANGELOG, original)
            }
            if (added) {
                git('restore', '--staged', '--', ...RELEASE_PATHS)
                if (staged && readFileSync(CHANGELOG, 'utf8') === original) git('add', '--', 'desktop/CHANGELOG.md')
            }
        }
    }
}

/** 严格从日志检查开始，确认后才允许修改本地文件和发布到远端。 */
async function release() {
    // 没有本次说明时，两种答案都结束命令；不创建模板，也不在终端录入正文。
    const resume = process.argv[2] === '--resume'
    const original = existsSync(CHANGELOG) ? readFileSync(CHANGELOG, 'utf8') : ''
    const entry = readReleaseNotes(original, pkg.version, resume)
    if (!entry) {
        if (await ask('未检测到本次更新说明。本次是否需要添加？')) {
            console.log('请手动在 desktop/CHANGELOG.md 顶部添加「## 未发布」和更新说明，再执行 bun run release。')
        }
        console.log('已停止发布，未修改任何文件。')
        return
    }

    // 只发布 Apple Silicon 正式包，开发构建无需发布凭据。
    if (process.argv.length > (resume ? 3 : 2)) throw new Error('请使用 bun run release 或 bun run release --resume。')
    if (process.platform !== 'darwin' || process.arch !== 'arm64') throw new Error('请在 M 系列 Mac 上发布。')
    if (!process.stdin.isTTY) throw new Error('请在交互式终端中发布。')
    if (config.updates?.github !== REPOSITORY) throw new Error('请检查 MyGo 的更新仓库。')
    if (!resume && !config.updates.privateKey && !process.env.MYGO_UPDATER_PRIVATE_KEY) {
        throw new Error('缺少 MyGo 更新签名私钥，请恢复原来的 mygo-update.key。')
    }
    if (!resume) checkSigningIdentity()

    // 中断恢复只能使用上次提交和原来的三个附件。
    const head = git('rev-parse', 'HEAD')
    console.log(`本次更新说明\n\n${entry.notes}\n`)
    const version = resume ? pkg.version : await chooseVersion(entry.version)
    const tag = `v${version}`
    let previous: Receipt | undefined
    if (resume) {
        if (!existsSync(RECEIPT)) throw new Error('本机没有可继续的发布记录。')
        previous = JSON.parse(readFileSync(RECEIPT, 'utf8')) as Receipt
        if (previous.commit !== head) throw new Error('源码提交已经变化，无法继续原来的发布。')
        checkArtifacts(version, entry.notes, previous)
    }

    // 确认前只读取远端信息，任何取消都不会修改版本、提交或创建草稿。
    checkSource(tag, head, resume)
    const plan = await preparePublication(version, resume, head)
    const action = resume ? '继续发布' : '构建并发布'
    console.log('将推送主仓库 main，发布 GitHub 正式版，并更新 jieci0825/homebrew-tap。')
    if (!(await ask(`确认${action} Screen Cut ${tag}？`))) return
    checkWorkspace(resume ? [] : ['desktop/CHANGELOG.md'])
    if (
        git('rev-parse', 'HEAD') !== head ||
        git('branch', '--show-current') !== 'main' ||
        readFileSync(CHANGELOG, 'utf8') !== original
    ) {
        throw new Error('确认期间源码或日志发生了变化，请重新执行。')
    }

    // 只推送已确认的提交，不强推，不覆盖已经上传的文件。
    const result = previous ?? buildRelease(version, entry.notes, original, entry.forVersion(version), head)
    try {
        checkWorkspace([])
        git('push', '--no-follow-tags', 'origin', `${result.commit}:refs/heads/main`)
        await publish(plan, version, entry.notes, result.commit, result.files)
    } catch (error) {
        console.error('发布尚未全部完成。请保留当前提交和构建目录，解决问题后执行 bun run release --resume。')
        throw error
    }
    unlinkSync(RECEIPT)
}

try {
    await release()
} catch (error) {
    console.error(error instanceof Error ? error.message : error)
    process.exitCode = 1
}

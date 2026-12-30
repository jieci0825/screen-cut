import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { basename, join, resolve } from 'node:path'

// codesign 用证书的 SHA-1 指纹定位钥匙串中的私钥。同名新证书无法沿用原有授权。
const SIGNING_IDENTITY = '586424951D8DAD3BA0F99F68BF2E2C5974AC823F'
const APP_NAME = 'Screen Cut.app'
const NESTED_CODE = ['Contents/Frameworks/libCapture.dylib', 'Contents/Resources/bin/ffmpeg']

/** 构建前确认发布机持有原证书和配套私钥。 */
export function checkSigningIdentity() {
    // 自签名证书无需设为系统信任，不能用只列出受信任身份的 -v。
    const identities = execFileSync('/usr/bin/security', ['find-identity', '-p', 'codesigning'], {
        encoding: 'utf8',
    })
    if (!identities.toUpperCase().split(/\s+/).includes(SIGNING_IDENTITY)) {
        throw new Error('未找到 Screen Cut Release 签名身份。请解锁钥匙串或从原 .p12 备份恢复证书及私钥。')
    }
}

/** 在 MyGo 制作 DMG 和更新归档之前，从内到外签名，保留录屏模块声明的麦克风权限。 */
function signApp(app: string) {
    // 自签名证书没有 Apple Team ID，沿用现有运行时设置，避免拦截录屏动态库。
    const args = ['--force', '--sign', SIGNING_IDENTITY, '--timestamp=none']
    for (const path of NESTED_CODE) {
        execFileSync('/usr/bin/codesign', [...args, '--preserve-metadata=entitlements', join(app, path)])
    }

    // 主程序的权限只应用于外层应用，不能用 --deep 签到内嵌程序上。
    const entitlements = 'modules/capture/swift/Entitlements.plist'
    execFileSync('/usr/bin/codesign', [...args, '--entitlements', entitlements, app])
}

/** 验证应用标识和实际签名证书，同时检查两个内嵌程序，拒绝临时签名。 */
function verifyApp(app: string) {
    // FFmpeg 在 Resources 下，需要单独验证其代码签名。
    const signer = `certificate leaf = H"${SIGNING_IDENTITY}"`
    const args = ['--verify', '--strict', '-R']
    for (const path of NESTED_CODE) {
        execFileSync('/usr/bin/codesign', [...args, `=${signer}`, join(app, path)])
    }

    // 固定录屏授权对应的应用标识，防止打包配置变化导致权限失效。
    execFileSync('/usr/bin/codesign', [...args, `=identifier "app.screencut.desktop" and ${signer}`, app])
}

/** 检查用户实际安装的两份应用，校验失败时中止发布。 */
export function verifyReleaseSignatures(dmg: string, archive: string) {
    // 两个包分别校验，失败时指出具体的附件。
    const dir = mkdtempSync(join(tmpdir(), 'screen-cut-release-'))
    const mount = join(dir, 'dmg')
    let mounted = false
    try {
        // 只在临时目录展开更新包，不改动 MyGo 已签名的归档。
        console.log(`正在校验更新包内的应用签名 · ${basename(archive)}`)
        execFileSync('/usr/bin/tar', ['-xzf', archive, '-C', dir, APP_NAME])
        verifyApp(join(dir, APP_NAME))

        // 只读挂载 DMG，避免在访达中打开安装窗口。
        console.log(`正在校验 DMG 内的应用签名 · ${basename(dmg)}`)
        mkdirSync(mount)
        const args = ['image', 'attach', '-readOnly', '-nobrowse', '-mountPoint', mount, resolve(dmg)]
        execFileSync('/usr/sbin/diskutil', args)
        mounted = true
        verifyApp(join(mount, APP_NAME))
    } finally {
        // 先弹出映像，避免在仍挂载着 DMG 时递归清理目录。
        if (mounted) execFileSync('/usr/sbin/diskutil', ['eject', mount])
        rmSync(dir, {
            recursive: true,
            force: true,
        })
    }
    console.log(`DMG 和更新包均已通过 Screen Cut Release 证书校验（${SIGNING_IDENTITY}）。`)
}

// 仅 MyGo 调用签名命令时修改应用，发布脚本导入本模块时只使用检查函数。
if (import.meta.main) {
    const app = process.argv[2]
    if (process.env.SCREEN_CUT_RELEASE !== '1' || !app || basename(app) !== APP_NAME) {
        throw new Error('请通过 bun run release 签名 Screen Cut。')
    }
    signApp(app)
}

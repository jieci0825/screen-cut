import { defineConfig } from 'mygo-cli'
import { existsSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'

import pkg from './package.json' with { type: 'json' }

// 发布机从仓库外读取密钥，其他开发者没有私钥也能在本地构建应用。
const updateKeyPath = join(homedir(), '.config', 'screen-cut', 'updates', 'mygo-update.key')
const macUpdates = {
    github: 'jieci0825/screen-cut',
    publicKey: 'NnutiYpjdb+09DeC0SImeLbrUH5F0tsvWLXi4nSSPdU=',
    privateKey: existsSync(updateKeyPath) ? updateKeyPath : undefined,
    changelog: 'CHANGELOG.md',
    // 首版采用完整更新包，手动发布时无需管理跨版本的增量文件。
    deltas: 0,
}

export default defineConfig({
    name: 'Screen Cut',
    identifier: 'app.screencut.desktop',
    version: pkg.version,
    devUrl: 'http://localhost:5173',
    devCommand: 'bun run dev:web',
    buildCommand: 'bun run build:web',
    frontendDist: 'dist',
    bindings: 'src/bridge/mygo.ts',
    out: 'build',
    updates: process.platform === 'darwin' ? macUpdates : undefined,
    macos: {
        minimumSystemVersion: '14.4',
        // 正式发布在打包前签好应用，日常构建沿用 MyGo 默认的临时签名。
        signCommand: process.env.SCREEN_CUT_RELEASE === '1' ? 'bun scripts/release-signing.ts %1' : undefined,
        infoPlist: {
            LSUIElement: true,
            CFBundleDevelopmentRegion: 'zh-Hans',
            CFBundleLocalizations: ['zh-Hans'],
        },
    },
})

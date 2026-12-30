import { chmodSync, copyFileSync, cpSync, mkdirSync, statSync } from 'node:fs'
import { join } from 'node:path'

// 只将本机目标平台的 FFmpeg 和依赖包提供的许可文件交给 MyGo。
const { platform, arch } = process
if (platform === 'darwin' && arch !== 'arm64') {
    throw new Error('macOS 版仅支持 M 系列芯片，请使用 arm64 版 Bun。')
}

const source = join('node_modules', '@seydx', `node-av-ffmpeg-lgpl-${platform}-${arch}`)
const system = platform === 'win32' ? 'windows' : platform
const cpu = arch === 'x64' ? 'amd64' : arch
const destination = join('resources', `${system}-${cpu}`, 'bin')
const executable = platform === 'win32' ? 'ffmpeg.exe' : 'ffmpeg'
const target = join(destination, executable)

mkdirSync(destination, {
    recursive: true,
})
copyFileSync(join(source, executable), target)
chmodSync(target, 0o755)
copyFileSync(join(source, 'LICENSE.md'), join(destination, 'LICENSE.md'))
cpSync(join(source, 'licenses'), join(destination, 'licenses'), {
    recursive: true,
})
console.log(`FFmpeg · ${system}-${cpu} · ${statSync(target).size} bytes`)

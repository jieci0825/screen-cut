import { defineConfig } from 'mygo-cli'

export default defineConfig({
    name: 'Screen Cut',
    identifier: 'app.screencut.desktop',
    version: '0.1.0',
    devUrl: 'http://localhost:5173',
    devCommand: 'bun run dev:web',
    buildCommand: 'bun run build:web',
    frontendDist: 'dist',
    bindings: 'src/bridge/mygo.ts',
    out: 'build',
    macos: {
        minimumSystemVersion: '14.4',
        signingIdentity: '-',
        infoPlist: {
            LSUIElement: true,
            CFBundleDevelopmentRegion: 'zh-Hans',
            CFBundleLocalizations: ['zh-Hans'],
        },
    },
})

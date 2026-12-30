# Screen Cut

Screen Cut 是一款轻量录屏工具，支持录制全屏、选区或单个窗口。录完后可以将选中的片段另存为 MP4，同时保留原片。

**macOS 版仅支持 M 系列芯片（arm64）。** 录屏、保存和预览原片需要 macOS 14.4 或更高版本。剪切并导出片段需要 macOS 26.0 或更高版本。

## 快速开始

先安装 Bun、Node.js 和 Go 1.27.5 或更高版本。

- **macOS** 需安装 Xcode（Swift 6）并使用 arm64 版 Bun。
- **Windows** 需安装 Rust（MSVC 工具链）、Visual Studio C++ 生成工具、Windows SDK 和 WebView2。

```sh
git clone https://github.com/jieci0825/screen-cut.git
cd screen-cut/desktop
bun install --frozen-lockfile
bun run dev
```

macOS 用户也可以在克隆后双击仓库根目录的 `start-dev.command` 启动。首次录制时，请按系统提示授予录屏权限。

## 录制与剪辑

1. 点击菜单栏或系统托盘中的 Screen Cut 图标。如需剪辑，先在「偏好设置 → 录制完成后」中选择「打开剪辑窗口」。
2. 从菜单选择「录制」，选好录制范围后点击「开始录制」。macOS 还可同时录制麦克风和系统声音。
3. 从菜单选择「停止」。原片默认保存在系统视频目录下的 `Screen Cut` 文件夹中。
4. 在剪辑窗口点击「剪切」，拖动选区两端，再点击「确认」导出片段。

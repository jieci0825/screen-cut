# Screen Cut

Screen Cut 是一款常驻 macOS 菜单栏的录屏工具。你可以录制全屏、选区或单个窗口，同时录下麦克风和系统声音。录完后，还能把需要的片段另存为 MP4，保留完整原片。

## 系统要求

仅支持搭载 Apple M 系列芯片的 Mac。**录屏和剪切对 macOS 的最低版本要求不同。**

| 功能 | 最低系统版本 |
| --- | --- |
| 录屏、预览原片 | macOS 14.4 |
| 剪切视频、导出 MP4 片段 | macOS 26.0 |

## 安装

### 下载 DMG

在[最新版本页面](https://github.com/jieci0825/screen-cut/releases/latest)的 **Assets** 中下载 `.dmg` 文件。打开后，将 Screen Cut 拖到「应用程序」文件夹。

### 使用 Homebrew

```sh
brew install --cask jieci0825/tap/screen-cut
```

### 首次打开时提示「Apple 无法验证“Screen Cut.app”」

当前版本尚未经过 Apple 公证。看到此提示时，先点按「完成」。**请先确认应用来源可信且文件未被篡改，再继续操作。**

建议前往「系统设置 → 隐私与安全性」，向下滚动并点按[「仍要打开」](https://support.apple.com/zh-cn/102445)，再按提示确认。

也可以在「终端」中运行以下命令，移除 Screen Cut 及其内部文件的下载隔离标记，然后从「应用程序」文件夹重新打开 Screen Cut。

```sh
xattr -dr com.apple.quarantine "/Applications/Screen Cut.app"
```

## 快速使用

Screen Cut 启动时不会弹出主窗口。点击屏幕顶部菜单栏中的 <img src="desktop/internal/host/tray.png" width="16" height="16" alt="Screen Cut"> 图标即可打开菜单。

> [!IMPORTANT]
> **打开应用后，菜单栏里找不到 Screen Cut 图标？**
>
> 菜单栏右侧的图标太多时，Screen Cut 可能排在这组图标的末尾（靠近屏幕中间），因空间不足而被隐藏。
>
> 1. 先切换到「访达」，将指针移到屏幕顶部，从时钟往左找。如果使用了菜单栏管理工具，请先展开隐藏的图标。
> 2. 如果仍看不到，暂时退出几个不常用的菜单栏应用，腾出空间。使用 macOS 26.0 或更高版本时，还可以在[「系统设置 → 菜单栏」](https://support.apple.com/zh-cn/guide/mac-help/mchlad96d366/mac)的「允许在菜单栏显示」列表中，确认 Screen Cut 已开启。
> 3. 找到图标后，按住 **Command（⌘）** 键，将图标沿菜单栏向右拖到时钟附近，方便下次使用。

Screen Cut 默认只保存原片。如果需要在录制后预览或剪切，请先在「偏好设置 → 录制完成后」中选择「打开剪辑窗口」。

1. 在菜单中选择「录制」，首次使用时按提示授予录屏权限。
2. 选择「全屏」「选区」或「窗口」，按需开启麦克风和系统声音，点击「开始录制」。
3. 点击菜单栏的 <img src="desktop/internal/host/recording.png" width="16" height="16" alt="录制中"> 图标，选择「停止」。原片默认保存在 `~/Movies/Screen Cut/`。
4. 在 **macOS 26.0 或更高版本**上，点击剪辑窗口中的「剪切」，拖动选区两端，再点击「确认」导出片段。

Screen Cut 启动后会自动检查更新。你也可以在菜单栏选择「检查更新…」。

<details>
<summary>从源码运行（macOS 开发）</summary>

先安装 arm64 版 Bun、Node.js、Go 1.27.5 或更高版本，以及 Xcode（Swift 6）。

```sh
git clone https://github.com/jieci0825/screen-cut.git
cd screen-cut/desktop
bun install --frozen-lockfile
bun run dev
```

也可以在克隆后双击仓库根目录的 `start-dev.command` 启动。

</details>

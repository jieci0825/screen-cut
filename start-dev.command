#!/bin/zsh
set -e

# 从访达双击时，工作目录可能是用户主目录。
cd "${0:A:h}/desktop"

# 只为当前开发进程补齐工具链，兼容未加载 fnm 的终端。
toolsDir="${SC_TOOLS:-$HOME/Library/Caches/screen-cut-mvp}"
path=(
    "$toolsDir/go/bin"
    "$toolsDir/bin"
    "${path[@]}"
    "${FNM_DIR:-$HOME/.local/share/fnm}/aliases/default/bin"
    "$HOME/.bun/bin"
    /opt/homebrew/bin
    /usr/local/bin
    /usr/local/go/bin
)
if [[ -d "$toolsDir/gopath" ]]; then
    export GOPATH="${GOPATH:-$toolsDir/gopath}"
fi

for tool in bun go node; do
    if ! command -v "$tool" >/dev/null; then
        print -u2 "找不到 $tool，请检查 $toolsDir 或系统 PATH 中的工具是否可用。"
        exit 1
    fi
done
if ! xcrun --find swift >/dev/null 2>&1; then
    print -u2 '找不到 Swift，请安装并打开 Xcode 完成首次配置。'
    exit 1
fi

# MyGo 和 Vite 共用固定端口，避免重复启动或连接到其他项目。
if /usr/sbin/lsof -nP -iTCP:5173 -sTCP:LISTEN >/dev/null; then
    print -u2 '端口 5173 已占用。若 Screen Cut Dev 已启动，请切回原窗口，否则请先关闭占用该端口的服务。'
    exit 1
fi

# 由 MyGo 自动选择开发证书，缺少证书时仍可调试界面。
if ! security find-identity -v -p codesigning | grep -Eq '"(Apple Development|Mac Developer): '; then
    print '未找到开发证书，将使用临时签名。重新编译后，macOS 可能再次要求录屏授权。'
    print '可在 Xcode → Settings → Accounts → Manage Certificates → + 中创建 Apple Development 证书。'
fi

if [[ ! -x node_modules/.bin/mygo || ! -x node_modules/.bin/vite ]]; then
    bun install --frozen-lockfile
fi

print '正在启动 Screen Cut Dev。开发期间请保留此终端窗口，按 Ctrl+C 可停止。'
exec bun run dev

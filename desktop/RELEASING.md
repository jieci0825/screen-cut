# Screen Cut 发布签名

在 `desktop` 目录执行 `bun run release`。脚本在打包前用同一张证书签署录屏库、FFmpeg 和主程序，提交前分别校验 DMG 和更新包里的应用。缺少原证书或私钥时，发布会停止。日常的 `bun run dev` 和 `bun run build` 无需这张证书。

网络中断后保留原提交和 `build` 目录，运行 `bun run release --resume`。续传会复核附件摘要和应用签名，复用已有文件，无需重新签名。

## 备份和换机

发布需要两份独立的凭据，请在换机或重装系统前分别备份。

1. 在「钥匙串访问」→「登录」→「我的证书」中展开 `Screen Cut Release`，确认下面有私钥。选中**应用签名证书和私钥**，通过「文件」→「导出项目」保存为加密的 `.p12`。将备份保存在仓库外的安全位置，密码另存。换机后将原文件导入新 Mac 的登录钥匙串。[Apple 导入和导出说明](https://support.apple.com/zh-cn/guide/keychain-access/kyca35961/mac)
2. 单独备份 **MyGo 更新签名私钥** `~/.config/screen-cut/updates/mygo-update.key`。换机时恢复到相同路径，或通过 `MYGO_UPDATER_PRIVATE_KEY` 提供原私钥内容。已安装的客户端会用内置公钥验证更新。

导入后用以下命令查找签名身份，核对输出中的指纹与 [发布脚本](scripts/release-signing.ts) 的 `SIGNING_IDENTITY` 一致。

```sh
security find-identity -p codesigning | grep 'Screen Cut Release'
```

自签名证书可能显示 `CSSMERR_TP_NOT_TRUSTED`，无需修改系统信任设置。保留原证书和应用标识 `app.screencut.desktop`。同名新证书的指纹不同，macOS 可能要求用户重新授权。[Apple 对跨版本应用身份的说明](https://developer.apple.com/documentation/technotes/tn3127-inside-code-signing-requirements)

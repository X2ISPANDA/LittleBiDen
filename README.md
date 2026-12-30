# 小壁登（LittleBiDen）

一款用 [viva](https://github.com/vivaui/viva)（Go 原生 GPU 界面，无 WebView）编写的 Windows 10/11 x64 壁纸应用。软件本体与壁纸源分离：壁纸源以「源包」（`pack.json`）形式托管在独立的 [LittleBiDen-Source](https://github.com/X2ISPANDA/LittleBiDen-Source) 仓库或任意 HTTPS 静态地址，通过订阅引入。

## 下载与运行

- 在 [Releases](https://github.com/X2ISPANDA/LittleBiDen/releases) 下载最新的 **Windows 安装包** `littleBiden-<版本>-windows-amd64-setup.exe`，双击按向导安装即可（安装到当前用户目录 `%LOCALAPPDATA%\Programs\小壁登`，无需管理员权限；安装完成后可勾选创建桌面快捷方式，开始菜单会创建快捷方式，可在“设置 → 应用”中卸载）。
- 也可以下载免安装压缩包 `littleBiden-<版本>-windows-amd64.zip`，解压后直接运行其中的 `littleBiden.exe`。
- 首次启动为空状态，可在主页选择：
  - **订阅官方源**：一键订阅 [LittleBiDen-Source](https://github.com/X2ISPANDA/LittleBiDen-Source) 的官方 `pack.json`；
  - **导入源包文件…**：选择本地源包 JSON（仓库自带的示例见 [`examples/pack.json`](examples/pack.json)）；
  - **添加自定义源**：手动填写图片直链或 JSON API。
- 数据默认保存在 `%APPDATA%\littleBiden\`，可用命令行参数 `--data-dir <路径>` 覆盖。

> 安装包与程序均未做代码签名，首次运行可能触发 Windows SmartScreen 提示（选择“更多信息 → 仍要运行”）。内置自动更新：启动时静默检查 [Releases](https://github.com/X2ISPANDA/LittleBiDen/releases) 上带 Ed25519 签名的更新源，在“设置 → 软件更新”可手动检查、显示进度、取消并一键安装，安装完成后程序会自动替换并重启。不读取旧版 WallpaperChanger 的数据。

## 功能

- 左侧导航的主页 / 收藏 / 设置；壁纸舞台与壁纸源卡片网格
- 取图方式：选中源、按分组随机、全部随机；支持 `direct` 直链与 `json` 路径解析；GIF 动图作为动态壁纸在桌面图标下层持续播放（cover 缩放居中裁切、按帧延时循环，前台有全屏窗口时自动暂停，应用退出后回落静态首帧）；GIF 与 WebP 同时保留首帧转码的 JPEG 作为静态回退（兼容未原生支持 WebP 壁纸的系统）；收藏动态壁纸时保留原 GIF
- 源包：导入本地源包文件、导出「我的源」为源包（保留 NSFW 标记）、订阅 GitHub 仓库或 raw 地址、官方源一键订阅（官方地址不可达时自动回退到 jsDelivr 镜像）
- 自动更新：启动时静默检查新版本，发现后左侧导航显示提示；设置页“软件更新”卡片支持手动检查、下载并安装、取消，下载/解压/安装均有状态提示；更新源（`latest.json` + `.sig`）与更新包均经 Ed25519 签名、大小与 SHA-256 校验
- 自动识别 Windows 系统代理（`HTTP_PROXY` / `HTTPS_PROXY` 环境变量优先）
- 托盘「立即换一张」、定时自动更换（可设置通知：不通知 / 仅失败时通知 / 每次更换都通知）、开机自启、单实例、失败时通知
- 收藏夹管理、壁纸缓存目录与收藏目录设置
- 设置页说明文字可鼠标选中并复制（Ctrl+C 或右键“复制”），官方源仓库地址旁提供“复制仓库地址”按钮
- 简体中文 / 繁體中文 / English（可跟随系统语言），深色 / 浅色 / 跟随系统外观（默认跟随 Windows 深浅色实时切换）；NSFW 源默认隐藏，可在添加/编辑本地源或右键菜单中标记 NSFW，主页源区提示条可快速显示/隐藏

## 从源码构建

需要 Go 1.27+ 与 viva v0.7.1（通过 `go tool viva` 使用）：

```sh
go tool viva dev .       # 开发运行（热重载）
go test ./...            # 无窗口测试
go tool viva build       # 发布构建 → build/littleBiden.exe
go tool viva package --target windows --format nsis,zip --no-sign   # 打包安装包与 zip → build/
```

打包 NSIS 安装包需要本机有 `makensis`（[NSIS](https://nsis.sourceforge.io) 3.x，位于 `PATH` 或 `NSIS_HOME` 所指向的目录）；`viva doctor` 会检查。若只要免安装压缩包，可只用 `--format zip`。

发布新版本时，把本次版本的安装包 `littleBiden-<版本>-windows-amd64-setup.exe` 与压缩包 `littleBiden-<版本>-windows-amd64.zip` 放进只含当前版本的干净目录，用 `go tool viva feed` 为该目录生成签名更新源 `latest.json` / `latest.json.sig`（Ed25519 私钥保存在仓库外，不入库），再将安装包、zip、`latest.json`、`latest.json.sig` 一起上传到对应的 GitHub Release（非 prerelease）；更新检查地址固定为 <https://github.com/X2ISPANDA/LittleBiDen/releases/latest/download/latest.json>。自动更新使用 zip 包替换程序，安装包供新用户下载安装。

## 文档

- [源包规范（Source Pack v1）](docs/source-pack-format.md)
- [源包 JSON Schema](docs/source-pack.schema.json)
- [功能文档与新项目结构大纲](docs/功能文档与新项目结构大纲.md)
- [示例源包](examples/pack.json)
- 官方源仓库：[X2ISPANDA/LittleBiDen-Source](https://github.com/X2ISPANDA/LittleBiDen-Source)

## 许可证

- 软件本体：[Apache-2.0](LICENSE)
- 官方源仓库中的源包内容与文档：CC0-1.0

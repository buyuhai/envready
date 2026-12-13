# build —— 桌面应用打包资源

本目录是 Wails 约定的打包资源位置（`wails.json` 的 `build:dir`）：

| 路径 | 作用 |
| --- | --- |
| `appicon.png` | 应用图标的 PNG 版本（打包与 Linux/macOS 使用） |
| `darwin/Info.plist` | macOS 应用包信息（bundle id、版本、图标） |
| `darwin/Info.dev.plist` | `wails dev` 使用的 macOS 应用包信息 |
| `windows/icon.ico` | Windows 可执行文件图标（多尺寸） |
| `windows/info.json` | Windows 文件属性模板（版本、公司名等） |
| `windows/wails.exe.manifest` | DPI 感知与通用控件清单 |

图标源文件同时放在 [`assets/icons/`](../assets/icons/)：`appicon.png` 与 `icon.ico` 两份内容一致。
替换图标时两处都要更新，避免打包结果与设计资源不一致。

`build/bin/` 是构建产物目录，已被 `.gitignore` 忽略。

> 发版时同步更新 `wails.json` 的 `info.productVersion`：它决定 Windows 文件属性里的版本号；
> Go 侧的 `--version` 由构建脚本的 `-ldflags` 注入，两者是独立的。

# EnvReady · 环境就绪

> 一键之后，环境就绪。

面向**零基础学生**（大一新生）的桌面程序：打开、按提示点几下，自动从**官方渠道**装好编程环境、
配好环境变量、跑一遍自检，并用自然语言告诉他"刚才做了什么、装在哪、下一步干什么"。

- **定位**：帮第一次写代码的人跨过"配环境"这道门槛。
- **平台**：Windows 优先；macOS / Linux 的环境变量写入已实现，安装流程待真机验证。

---

## 它是什么，不是什么

**是**：一个"替你去官网把东西取回来、校验、装好并配好"的引导程序。

**不是**：

- 不是包管理器——不维护自己的软件源，只做官方渠道的搬运与校验；
- 不重新分发任何安装包——程序本体开源托管，资源一律直取官方；
- 不写系统目录、不提权——只碰用户级位置（`HKCU`、用户 home）；
- 不假装"进度条走完就等于装好"——每次安装都会真的跑一次自检。

---

## 当前阶段

**S3（图形客户端）进行中**：图形界面已能走完「选目标 → 确认 → 安装 → 结果 → 下一步」，
并能为 EnvReady 管理的 MinGW 生成一份可直接使用的 VS Code 配置（含练习项目、已有项目配置、
同名文件备份）。安装内核仍可用 `envready install` 独立复现。

当前版本 **v0.3.0**，变更见 [CHANGELOG.md](CHANGELOG.md)。

阶段计划见 [设计文档/14-里程碑与任务拆分.md](设计文档/14-里程碑与任务拆分.md)：

| 阶段 | 内容 | 状态 |
| --- | --- | --- |
| S0 | 工程准备（仓库、CI、规范落地） | ✅ 已完成 |
| S1 | 清单与下载内核 | ✅ 已完成 |
| S2 | 安装与环境变量 | ✅ 已完成 |
| S3 | 图形客户端 | ← 当前 |
| S4 | 自更新 | 未开始 |
| S5 | 云端巡检与发布 | 未开始 |
| S6 | 试用与迭代 | 未开始 |

---

## 快速开始

构建需要 Go 1.27+ 与 Wails CLI v2（图形界面）；**用户的机器上不需要 Go 或 Wails**
（产物是单文件原生可执行程序）。

```powershell
# 可选：打开已配置好的开发窗口（仓库同级有 _tools\go 时最省事）
scripts\dev-shell.cmd

# 构建（注入版本号、提交号、构建时间）
scripts\build.cmd v0.3.0

# 只下载并校验
bin\envready.exe fetch mingw --manifest assets\manifests\mingw.example.json --extract-to .\out

# 完整安装：下载 → 校验 → 解压 → 自检 → 写环境变量
bin\envready.exe install python --manifest assets\manifests\python-embed.example.json

# 打开图形界面：5 步引导（选目标 → 确认 → 安装 → 结果 → 下一步）
# 装好 C/C++ 后，第 5 步可以创建练习项目，或为已有代码文件夹生成 .vscode 配置
bin\envready-gui.exe
```

`install` 的常用参数：

| 参数 | 作用 |
| --- | --- |
| `--env-root <目录>` | 指定环境根目录（默认在程序数据目录下） |
| `--dest <目录>` | 安装包缓存目录 |
| `--backup <目录>` | 环境变量备份目录 |
| `--no-env` | 只安装，不写环境变量 |
| `--force` | 同版本已存在时覆盖重装 |

一次成功安装的输出：

```
已安装：python 3.12.4
位置：C:\Users\you\AppData\Local\EnvReady\envs\python\3.12.4
自检：通过（版本 3.12.4）
环境变量：已更新（备份 …\env-backup\env-python-20261115-120000.json）
接下来：
  - 嵌入式包不含 pip，仅用于链路验证。
```

> **MinGW 不能装在含空格的路径下**（其链接器不会给内部路径加引号）。
> 程序会在安装前拒绝，并给出建议路径与可直接复制的重试命令。

---

## 怎么构建

```text
# 推荐：构建启动器 + 图形界面（注入版本信息）
scripts\build.cmd v0.3.0

# 只构建命令行内核（不需要 Wails 或 GUI 系统库）
go build -trimpath -o bin/envready.exe ./cmd/envready

# 只构建图形界面（需要 Wails CLI）
wails build -tags gui

# 质量门禁（与 CI 完全一致，提交前本地跑一遍）
gofmt -l .                    # 应无输出
go vet ./...
golangci-lint run --timeout=5m
go test ./...
```

图形界面代码用 `gui` 构建标签隔离；本地可额外跑
`go vet -tags gui ./...` 与 `golangci-lint run --build-tags gui`。
CI 已在三平台构建图形界面；Linux 会自动安装 GTK/WebKit 开发包，
并按发行版是否提供 webkit2gtk-4.1 追加 `webkit2_41` 标签。

国内网络拉不到模块时可先设置：`$env:GOPROXY = 'https://goproxy.cn,direct'`。

本地环境脚本见 [scripts/dev-env.ps1](scripts/dev-env.ps1)（只影响当前会话，不修改系统环境）。

---

## 目录结构

| 路径 | 作用 |
| --- | --- |
| `cmd/envready` | **启动器**入口：读指针、拉起对应版本主程序、必要时回退（S4 实现） |
| `cmd/envready-gui` | **主程序**入口：图形界面（Wails 装配在 `internal/gui`） |
| `main.go` / `wails.json` | Wails CLI 的构建入口与配置（CLI 只认项目根目录的 main 包） |
| `internal/` | 按职责分包，见下表 |
| `frontend/` | 界面资源，编译时 embed 进主程序 |
| `assets/manifests/` | 内置示例索引与组件清单（编译进二进制，作为默认组件目录） |
| `assets/embed.go` | 用 `go:embed` 提供内置清单快照 |
| `assets/icons/` | 程序图标源文件（PNG / ICO，与 `build/` 下的打包副本一致） |
| `build/` | Wails 打包资源：图标、Windows 清单；`build/bin/` 为产物 |
| `tools/` | 清单抓取 / 巡检 / 生成脚本（S5） |
| `设计文档/` | 15 份设计文档，是实现的依据 |
| `思路收集.txt` | 决策与踩坑记录，含每次实测的结论 |
| `CONTRIBUTING.md` | 提交信息、版本号与发布流程的规范（CI 会检查） |
| `交接说明.md` | 接手者先读：现状、代码地图、环境坑、待办与验证清单 |
| `scripts/` | 本地开发脚本 |

`internal/` 各包（✅ 已实现 / ⏳ 未实现）：

| 包 | 职责 |
| --- | --- |
| `paths` ✅ | 三平台目录推导；APP_ROOT（可更新）与 ENV_ROOT（用户资产）严格分离 |
| `component` ✅ | 组件 / 版本 / 平台数据模型与字段自洽校验 |
| `manifest` ✅ | 索引 / 组件清单解析与 schema 版本闸门 |
| `download` ✅ | 多镜像测速、断点续传、分层超时、边下边算校验和 |
| `archive` ✅ | 文件头识别与安全解压（拒绝路径穿越与符号链接） |
| `install` ✅ | 安装引擎：布局、原子落盘、安装记录、自检与冒烟、空格策略 |
| `envvar` ✅ | 环境变量写入与回滚（Windows 注册表 / Unix rc 幂等块） |
| `editor` ✅ | 生成 VS Code 四份配置、练习项目与 `.bak` 备份；只写用户选中的文件夹 |
| `app` ✅ | 编排层：`fetch` / `install`、组件目录、状态检测与编辑器配置的单一入口 |
| `gui` ✅ | Wails 窗口装配、原生文件夹选择器与启动参数；GUI 代码用 `gui` 构建标签隔离 |
| `buildinfo` ✅ | 构建期注入的版本信息 |
| `logging` ⏳ | 操作记录与诊断日志 |
| `detect` ✅ | 四状态检测：环境根 / 安装记录 / PATH / 外部命令；只读 |
| `ui` ✅ | Wails 绑定层：版本、环境位置、组件列表/详情与状态、验证命令、安装、阶段/进度事件、取消、当前任务、VS Code 配置 |
| `i18n` ⏳ | 文案 |
| `update` ⏳ | 自更新（S4） |

依赖方向是单向的：
`gui → ui → app → {update, install, detect, editor, manifest} → {download, archive, envvar, paths, component, assets, logging}`。
反向依赖视为设计事故（见 [设计文档/01-工程结构与代码规范.md](设计文档/01-工程结构与代码规范.md)）。

---

## 已知限制

- 安装方式只支持 `install_kind=archive`；`installer / portable / npm` 尚未实现
- 还没有 `uninstall`
- 5 步引导界面已可用；目前只使用清单推荐版本，不能选择其他版本
- VS Code 配置生成只支持 **EnvReady 自己安装的 MinGW**；系统里已有的外部编译器暂不生成，
  也不检测/安装 VS Code 本身
- 配置中没有开启“保存时自动格式化”：MinGW 不自带 `clang-format`，开了只会得到一条报错
- 设置页、诊断信息尚未实现
- 组件目录目前使用内置示例清单（云端清单与生产快照在 S5 接入）
- 状态检测尚未覆盖常见安装路径（如 `Program Files`）；外部安装只按命令存在性判为“待验证”
- `.active.json` 目前只读取；写入与版本切换尚未实现
- Windows 已完整验证；macOS / Linux 只实现了环境变量写入，安装流程未在真机跑通
- **MinGW 不能装在含空格的路径下**（`ld.exe` 不给内部路径加引号）
- 解压暂不支持符号链接与硬链接（安全考虑一律拒绝）；macOS 的 `.app` 依赖链接，属 macOS 支持的前置任务
- 清单尚未签名（首期）：校验和来自清单自身，信任根链条见 [设计文档/11-安全与信任模型.md](设计文档/11-安全与信任模型.md)

---

## 设计依据

本项目的每一条设计决定都能追溯到两份材料：

1. **参考实现 murig（原 env-auto-setup）的完整源码分析与下载链路实测**——
   218 条内置直链逐条验证、26 个版本抓取器全部真跑，定位 35 项缺陷；
2. **前期自研的 MinGW-w64 一键安装脚本**——其中"备份—去重—类型保持—广播—回读校验—可还原"
   这一套做法已被验证有效，本项目继承之。

---

## 怎么参与

提交前请本地跑完上面四条门禁。**提交信息格式、版本号规则与发布流程见 [CONTRIBUTING.md](CONTRIBUTING.md)**，
CI 会逐条校验本次推送引入的提交。

CI 会在 Ubuntu / macOS / Windows 三个平台各跑一遍，其中两道门禁值得特别说明：

- **版本注入断言**：用 `-ldflags` 构建真程序并断言版本号与提交号出现——
  否则 `-X` 写错时 CI 会假绿（早期就踩过）。
- **注册表集成测试跳过即失败**：仅 Windows 执行；出现 `SKIP` 直接判失败——
  因为 `go test` 里 skip 和 pass 都显示 `ok`，跳过等于没验证。

提交信息请写清"为什么"，而不只是"改了什么"。

---

## 许可

[MIT](LICENSE)。本项目**下载**的第三方工具链遵循其各自许可，与本项目许可无关；
本项目不重新分发任何第三方安装包。

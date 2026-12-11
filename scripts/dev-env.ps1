# 本文件负责：为本地开发准备环境变量。
#
# 用法（在 PowerShell 里，注意前面有一个点，表示"在当前会话中执行"）：
#     . .\scripts\dev-env.ps1
#
# 设计约束：
#   - 只影响当前 PowerShell 会话，不修改系统环境变量、不改注册表、不需要管理员权限；
#   - 工具链装在仓库同级目录 _tools\ 下，不污染系统目录；
#   - 本机的 curl/git 默认走 schannel 会失败，因此这里把 git 的 TLS 后端切到 openssl。

$ErrorActionPreference = 'Stop'

$repoRoot = Split-Path -Parent $PSScriptRoot
$toolsDir = Join-Path (Split-Path -Parent $repoRoot) '_tools'

$goRoot = Join-Path $toolsDir 'go'
if (-not (Test-Path (Join-Path $goRoot 'bin\go.exe'))) {
    throw "未找到 Go 工具链：$goRoot\bin\go.exe。请先把 Go 解压到 $goRoot。"
}

$env:GOROOT = $goRoot
$env:PATH = (Join-Path $goRoot 'bin') + ';' + $env:PATH

$env:GOPATH = Join-Path $toolsDir 'gopath'
$env:GOMODCACHE = Join-Path $env:GOPATH 'pkg\mod'
$env:GOTMPDIR = Join-Path $toolsDir 'gotmp'

# 构建缓存默认落在用户目录（%LOCALAPPDATA%\go-build）。这里改到工具目录下，
# 一是避免污染用户目录，二是在受限环境里用户目录可能不可写。
$env:GOCACHE = Join-Path $toolsDir 'gocache'
New-Item -ItemType Directory -Force -Path $env:GOCACHE, $env:GOTMPDIR, $env:GOPATH | Out-Null

# proxy.golang.org 与 sum.golang.org 在部分网络下不可达，使用国内镜像
$env:GOPROXY = 'https://goproxy.cn,direct'

# 固定使用 _tools 里的 Go：避免 go.mod 要求更高版本时自动下载另一套工具链，
# 那样会绕过本目录的隔离约定，也让构建结果依赖网络。
$env:GOTOOLCHAIN = 'local'

# 本地安装的 Go 工具（golangci-lint 等）放这里，并加入 PATH
$env:GOBIN = Join-Path $toolsDir 'bin'
$env:PATH = $env:GOBIN + ';' + $env:PATH

# golangci-lint 默认把缓存写到用户目录，这里改到工具目录下（与 GOCACHE 同理）
$env:GOLANGCI_LINT_CACHE = Join-Path $toolsDir 'golangci-cache'
New-Item -ItemType Directory -Force -Path $env:GOBIN, $env:GOLANGCI_LINT_CACHE | Out-Null

# ---- S3 图形界面的工具链检查 ----
# 缺什么在这里说清楚，而不是等 wails build 跑到一半才报错。

$wailsExe = Join-Path $toolsDir 'bin\wails.exe'
if (Test-Path $wailsExe) {
    Write-Host "Wails: $wailsExe"
} else {
    Write-Warning "未找到 Wails CLI：$wailsExe（S3 图形界面需要它）"
}

$node = Get-Command node -ErrorAction SilentlyContinue
if ($node) {
    Write-Host "Node : $(& node --version)"
} else {
    Write-Warning "未找到 Node.js（前端有构建步骤时需要；纯 HTML 资源可不依赖它）"
}

# WebView2 是 Wails 在 Windows 上的运行时；缺失时程序能编译但打不开窗口。
# 同时检查机器级与用户级安装位置，因为 WebView2 允许 per-user 安装。
$wv2Keys = @(
    'HKLM:\SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}',
    'HKCU:\SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}'
)
$wv2Version = $null
foreach ($key in $wv2Keys) {
    $item = Get-ItemProperty -Path $key -ErrorAction SilentlyContinue
    if ($item -and $item.pv) {
        $wv2Version = $item.pv
        break
    }
}
if ($wv2Version) {
    Write-Host "WebView2: $wv2Version"
} else {
    Write-Warning "未检测到 WebView2 运行时；Wails 窗口无法启动，请安装 Microsoft Edge WebView2 Runtime。"
}

# 让 git 使用 openssl 后端（本机 schannel 不可用）
$env:GIT_SSL_BACKEND = 'openssl'

Write-Host "Go  : $(& go version)"
Write-Host "GOPATH: $env:GOPATH"
Write-Host "GOPROXY: $env:GOPROXY"
Write-Host "本会话已就绪（不修改系统环境）。"

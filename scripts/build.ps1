# 本文件负责：构建两个可执行文件，并把版本信息注入进去。
#
# 用法（在仓库根目录）：
#     .\scripts\build.ps1                 # 版本取 dev
#     .\scripts\build.ps1 -Version v0.1.0 # 指定版本
#
# 产物：bin\envready.exe（启动器）与 bin\envready-gui.exe（主程序）
#
# 说明：版本、提交号、构建时间通过链接器 -X 注入 internal/buildinfo，
# 因此无需改动源码即可让 --version 与日志显示正确信息（发版流程在 S4/S5 接入）。

param(
    [string]$Version = 'dev'
)

$ErrorActionPreference = 'Stop'
$repoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $repoRoot

# ---- 找到 Go：优先用 PATH 里的，其次用仓库同级 _tools\go（本项目约定的本地工具链位置）----
$goExe = $null
$cmd = Get-Command go -ErrorAction SilentlyContinue
if ($cmd) {
    $goExe = $cmd.Source
} else {
    $localGo = Join-Path (Split-Path -Parent $repoRoot) '_tools\go\bin\go.exe'
    if (Test-Path $localGo) {
        $goExe = $localGo
        $env:PATH = (Split-Path -Parent $localGo) + ';' + $env:PATH
        Write-Host "使用本地 Go 工具链：$localGo"
    }
}
if (-not $goExe) {
    throw '未找到 Go。请把 Go 解压到仓库同级目录 _tools\go，或把它加入 PATH（可用 scripts\dev-shell.cmd 打开已配置的窗口）。'
}

# ---- Go 的模块/构建缓存与代理 ----
# 默认路径在用户目录（%USERPROFILE%\go、%LOCALAPPDATA%\go-build），受限环境可能不可写；
# 本项目约定工具链缓存都放仓库同级 _tools。这里与 dev-env.ps1 保持一致，
# 保证直接双击 build.cmd（没有先执行 dev-env.ps1）也能用到已缓存的依赖与可达的代理。
$toolsDir = Split-Path -Parent $repoRoot
$localGopath = Join-Path $toolsDir 'gopath'
if (Test-Path $localGopath) {
    if (-not $env:GOPATH) { $env:GOPATH = $localGopath }
    if (-not $env:GOMODCACHE) { $env:GOMODCACHE = Join-Path $env:GOPATH 'pkg\mod' }
}
$localGocache = Join-Path $toolsDir 'gocache'
if (-not $env:GOCACHE -and (Test-Path $localGocache)) { $env:GOCACHE = $localGocache }
if (-not $env:GOPROXY) { $env:GOPROXY = 'https://goproxy.cn,direct' }
if (-not $env:GOTOOLCHAIN) { $env:GOTOOLCHAIN = 'local' }

# ---- 构建缓存：默认落在用户目录；若该目录不可写（受限环境），退到工具目录 ----
if (-not $env:GOCACHE) {
    $defaultCache = (& $goExe env GOCACHE 2>$null)
    $usable = $false
    if ($defaultCache) {
        try {
            $probe = Join-Path $defaultCache ('probe-' + [guid]::NewGuid().ToString('N'))
            New-Item -ItemType Directory -Path $probe -Force -ErrorAction Stop | Out-Null
            Remove-Item $probe -Recurse -Force -ErrorAction SilentlyContinue
            $usable = $true
        } catch {
            $usable = $false
        }
    }
    if (-not $usable) {
        $env:GOCACHE = Join-Path (Split-Path -Parent $repoRoot) '_tools\gocache'
        New-Item -ItemType Directory -Force -Path $env:GOCACHE | Out-Null
        Write-Host "默认构建缓存不可写，改用：$env:GOCACHE"
    }
}

# 提交号取不到时用 none，仍然是可读的
$commit = 'none'
try { $commit = (& git rev-parse --short HEAD 2>$null) } catch { }
if (-not $commit) { $commit = 'none' }

$buildDate = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')

$ldflags = @(
    "-X github.com/buyuhai/envready/internal/buildinfo.Version=$Version",
    "-X github.com/buyuhai/envready/internal/buildinfo.Commit=$commit",
    "-X github.com/buyuhai/envready/internal/buildinfo.BuildDate=$buildDate"
) -join ' '

# ---- 找到 Wails：优先 PATH，其次仓库同级 _tools\bin（与 Go 工具链同一约定）----
$wailsExe = $null
$wailsCmd = Get-Command wails -ErrorAction SilentlyContinue
if ($wailsCmd) {
    $wailsExe = $wailsCmd.Source
} else {
    $localWails = Join-Path (Split-Path -Parent $repoRoot) '_tools\bin\wails.exe'
    if (Test-Path $localWails) {
        $wailsExe = $localWails
        $env:PATH = (Split-Path -Parent $localWails) + ';' + $env:PATH
        Write-Host "使用本地 Wails CLI：$localWails"
    }
}
if (-not $wailsExe) {
    throw '未找到 Wails CLI。请把 Wails 放到仓库同级 _tools\bin，或加入 PATH（见 scripts\dev-env.ps1）。'
}

New-Item -ItemType Directory -Force -Path (Join-Path $repoRoot 'bin') | Out-Null

Write-Host "构建版本：$Version  提交：$commit  时间：$buildDate"

# 启动器：普通 Go 程序，不需要 GUI 依赖
& $goExe build -trimpath -ldflags $ldflags -o bin/envready.exe ./cmd/envready
if ($LASTEXITCODE -ne 0) { throw "启动器构建失败（exit $LASTEXITCODE）" }

# 图形界面：由 Wails CLI 构建（生成图标、Windows 清单与 GUI 子系统可执行文件）。
# 构建标签来自 wails.json 的 build:tags（gui），这里不再重复传 -tags。
# 输出文件名显式带 .exe：Wails 的 -o 参数不会自动补扩展名。
& $wailsExe build -clean -ldflags $ldflags -o envready-gui.exe
if ($LASTEXITCODE -ne 0) { throw "图形界面构建失败（exit $LASTEXITCODE）" }

$guiBuilt = Join-Path $repoRoot 'build\bin\envready-gui.exe'
if (-not (Test-Path $guiBuilt)) {
    throw "Wails 构建完成但找不到产物：$guiBuilt"
}
Copy-Item $guiBuilt (Join-Path $repoRoot 'bin\envready-gui.exe') -Force

Get-ChildItem (Join-Path $repoRoot 'bin') | Select-Object Name, Length | Format-Table -AutoSize
Write-Host '构建完成。'

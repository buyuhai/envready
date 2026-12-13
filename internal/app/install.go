// 本文件负责：把"清单 → 安装 → 环境变量"串成一次安装操作。
// 边界：不含命令行解析；图形界面在 S3 复用同一入口。

package app

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/download"
	"github.com/buyuhai/envready/internal/envvar"
	"github.com/buyuhai/envready/internal/install"
	"github.com/buyuhai/envready/internal/manifest"
)

// InstallRequest 描述一次安装请求。
type InstallRequest struct {
	// Key 是组件标识，用于与清单内容核对。
	Key string
	// Version 为空时使用推荐版本。
	Version string
	// ManifestSource 是组件清单位置：本地路径或 https 地址。
	ManifestSource string
	// EnvRoot 是环境根目录。
	EnvRoot string
	// Downloads 是安装包缓存目录。
	Downloads string
	// BackupDir 是环境变量备份目录。
	BackupDir string
	// SkipEnv 为 true 时只安装、不写环境变量。
	SkipEnv bool
	// Force 允许覆盖已存在的同版本。
	Force bool
	// Client 可注入 HTTP 客户端。
	Client *http.Client
	// Progress 是下载进度回调。
	Progress func(Progress)
	// Runner 可注入命令执行器（测试用）。
	Runner install.Runner
	// OnPhase 在安装进入下载 / 解压 / 自检 / 写环境变量时调用，可为 nil。
	OnPhase func(Phase)
	// OnDownloadEvent 接收下载镜像、重试与校验事件，可为 nil。
	OnDownloadEvent func(download.Event)
	// OnEnvChange 在环境变量写入后（无论成功失败）收到变更凭据，可为 nil。
	OnEnvChange func(envvar.Change, error)
}

// InstallResult 是一次安装的结果。
type InstallResult struct {
	Component     string
	Version       string
	Dir           string
	Verified      bool
	VerifyVersion string
	// VerifyOutput 是自检命令的原始输出；结果页的"查看详情"会展示它。
	VerifyOutput string
	EnvChanged   bool
	BackupFile   string
	// PostNotes 是装完之后必须展示给用户的人工操作提示。
	PostNotes []string
}

// Install 执行一次完整安装：下载 → 校验 → 解压 → 自检 → 写环境变量。
//
// 失败：清单读取/解析失败、平台不支持、安装失败、自检失败（已回滚）、环境变量写入失败。
// 副作用：在 EnvRoot 下创建版本目录；必要时修改用户环境变量并写备份。
func Install(ctx context.Context, req InstallRequest) (InstallResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	raw, err := loadManifest(ctx, req.ManifestSource, req.Client)
	if err != nil {
		return InstallResult{}, err
	}
	return InstallFromManifest(ctx, req, raw)
}

// InstallFromManifest 使用已经加载的组件清单字节执行安装。
//
// 供已经拿到清单的调用方（组件目录、缓存）复用同一条安装流水线；
// 这样前端不需要、也不能指定清单地址或路径。
//
// 失败：清单为空或不合法、平台不支持、安装失败、自检失败（已回滚）、环境变量写入失败。
// 副作用：与 Install 相同。
func InstallFromManifest(ctx context.Context, req InstallRequest, raw []byte) (InstallResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(raw) == 0 {
		return InstallResult{}, fmt.Errorf("%w: 组件清单为空", manifest.ErrInvalidManifest)
	}
	return installParsed(ctx, req, raw)
}

// installParsed 是 Install 与 InstallFromManifest 共用的后半段。
func installParsed(ctx context.Context, req InstallRequest, raw []byte) (InstallResult, error) {
	c, err := manifest.ParseComponent(raw)
	if err != nil {
		return InstallResult{}, err
	}
	if req.Key != "" && c.Key != req.Key {
		return InstallResult{}, fmt.Errorf("清单里是组件 %q，与请求的 %q 不一致", c.Key, req.Key)
	}

	ver, ok := pickVersion(c, req.Version)
	if !ok {
		return InstallResult{}, fmt.Errorf("组件 %s 没有可用版本", c.Key)
	}
	plat, ok := ver.PlatformFor(runtime.GOOS, runtime.GOARCH)
	if !ok {
		return InstallResult{}, fmt.Errorf("%w: %s（%s）", ErrPlatformMissing,
			component.PlatformKey(runtime.GOOS, runtime.GOARCH), ver.Version)
	}
	if plat.InstallKind != component.InstallArchive {
		return InstallResult{}, fmt.Errorf("%w: install_kind=%s（首期只支持 archive）", ErrUnsupportedKind, plat.InstallKind)
	}

	res, err := install.Run(ctx, install.Request{
		Component:       c,
		Version:         ver,
		Platform:        plat,
		EnvRoot:         req.EnvRoot,
		Downloads:       req.Downloads,
		Client:          req.Client,
		Progress:        adaptProgress(req.Progress),
		Force:           req.Force,
		Runner:          req.Runner,
		OnPhase:         req.OnPhase,
		OnDownloadEvent: req.OnDownloadEvent,
	})
	if err != nil {
		return InstallResult{}, err
	}

	out := InstallResult{
		Component:     c.Key,
		Version:       ver.Version,
		Dir:           res.Dir,
		Verified:      res.Verified,
		VerifyVersion: res.VerifyVersion,
		VerifyOutput:  res.VerifyOutput,
		PostNotes:     ver.PostNotes,
	}

	// 环境变量：目录取"版本目录 + 清单里的子目录"，绝不写相对路径
	dirs := make([]string, 0, len(c.Env.Path.Dirs))
	for _, d := range c.Env.Path.Dirs {
		dirs = append(dirs, filepath.Join(res.Dir, d))
	}
	if !req.SkipEnv && (len(dirs) > 0 || strings.TrimSpace(c.Env.HomeVar) != "") {
		if req.OnPhase != nil {
			req.OnPhase(PhaseConfigure)
		}
		change, aerr := envvar.Apply(envvar.Plan{
			Component: c.Key,
			HomeVar:   c.Env.HomeVar,
			HomeValue: res.Dir,
			Dirs:      dirs,
			Position:  c.Env.Path.Position,
			BackupDir: req.BackupDir,
		})
		if req.OnEnvChange != nil {
			req.OnEnvChange(change, aerr)
		}
		if aerr != nil {
			// 程序已经装好，只是环境没生效：保留目录，明确告知而不是假装成功
			return out, fmt.Errorf("程序已安装到 %s，但写入环境变量失败：%w", res.Dir, aerr)
		}
		out.EnvChanged = true
		out.BackupFile = change.BackupFile
	}
	return out, nil
}

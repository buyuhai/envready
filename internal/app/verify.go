// 本文件负责：对已安装的组件重新跑一次自检与冒烟验证（不重新下载、不改环境变量）。
// 边界：只读安装目录并执行清单里的验证命令；由 ui 在帮助页/设置页调用。

package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/install"
)

var (
	// ErrVerifyRequest 表示重新验证请求不合法。
	ErrVerifyRequest = errors.New("重新验证请求不合法")
	// ErrVerifyUnavailable 表示该组件缺少可执行的自检定义。
	ErrVerifyUnavailable = errors.New("该组件没有可用的自检定义")
)

// VerifyRequest 描述一次重新验证。
type VerifyRequest struct {
	// Key 是组件标识。
	Key string
	// Version 为空时使用当前激活版本。
	Version string
	// EnvRoot 是环境根目录。
	EnvRoot string
	// Component 是已经加载的组件清单。
	Component *component.Component
	// PathValue 为空时读取用户 PATH；测试或诊断可注入。
	PathValue string
	// Runner 可注入命令执行器（测试用）。
	Runner install.Runner
}

// VerifyResult 是重新验证的结果。
type VerifyResult struct {
	Key           string
	Version       string
	Dir           string
	VerifyVersion string
	// Output 是自检命令的原始输出。
	Output string
	// SmokeChecked 表示是否执行了冒烟验证。
	SmokeChecked bool
}

// VerifyInstalled 对已安装版本重新执行自检与冒烟验证。
//
// 失败：参数非法、没有自管安装、清单缺少验证定义、命令执行失败。
// 副作用：只读安装目录；会启动子进程。
func VerifyInstalled(ctx context.Context, req VerifyRequest) (VerifyResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := strings.TrimSpace(req.Key)
	if key == "" {
		return VerifyResult{}, fmt.Errorf("%w：缺少组件名", ErrVerifyRequest)
	}
	if req.Component == nil {
		return VerifyResult{}, fmt.Errorf("缺少组件清单：%s", key)
	}
	if key != req.Component.Key {
		return VerifyResult{}, fmt.Errorf("清单里是组件 %q，与请求的 %q 不一致", req.Component.Key, key)
	}
	envRoot := strings.TrimSpace(req.EnvRoot)
	if envRoot == "" {
		return VerifyResult{}, fmt.Errorf("%w：缺少环境根目录", ErrVerifyRequest)
	}

	st, err := Detect(ctx, DetectRequest{
		Key:       key,
		EnvRoot:   envRoot,
		Component: req.Component,
		PathValue: req.PathValue,
	})
	if err != nil {
		return VerifyResult{}, err
	}
	dir, version, err := chooseInstalledVersion(st, strings.TrimSpace(req.Version))
	if err != nil {
		return VerifyResult{}, err
	}
	ver, ok := req.Component.Version(version)
	if !ok || ver.Verify == nil || strings.TrimSpace(ver.Verify.Command) == "" {
		return VerifyResult{}, fmt.Errorf("%w：清单里没有 %s 的自检定义", ErrVerifyUnavailable, version)
	}

	out, found, err := install.RunVerify(ctx, dir, req.Component.Env.Path.Dirs, ver.Verify, req.Runner)
	res := VerifyResult{
		Key:           key,
		Version:       version,
		Dir:           dir,
		VerifyVersion: found,
		Output:        out,
	}
	if err != nil {
		return res, err
	}

	if ver.Verify.Smoke != nil {
		bin, lerr := install.LocateCommand(dir, req.Component.Env.Path.Dirs, ver.Verify.Command)
		if lerr != nil {
			return res, lerr
		}
		if serr := install.RunSmoke(ctx, bin, ver.Verify.Smoke, req.Runner); serr != nil {
			return res, serr
		}
		res.SmokeChecked = true
	}
	return res, nil
}

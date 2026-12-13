// 本文件负责：把"检测已安装的 C/C++ 编译器 → 解析绝对路径 → 生成 VS Code 配置"串起来。
// 边界：不做文件内容拼装（internal/editor）、不弹文件夹选择框（internal/gui）、不改环境变量。

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/editor"
	"github.com/buyuhai/envready/internal/install"
)

// EditorComponentKey 是首期支持生成编辑器配置的组件。
const EditorComponentKey = "mingw"

var (
	// ErrEditorRequest 表示编辑器配置请求不合法。
	ErrEditorRequest = errors.New("编辑器配置请求不合法")
	// ErrEditorUnsupported 表示该组件暂不支持生成编辑器配置。
	ErrEditorUnsupported = errors.New("暂不支持为该组件生成编辑器配置")
	// ErrNoManagedInstall 表示没有找到由 EnvReady 管理的安装版本。
	ErrNoManagedInstall = errors.New("没有找到由 EnvReady 安装的版本")
	// ErrEditorHeaders 表示安装目录里缺少头文件目录，无法生成 IntelliSense 配置。
	ErrEditorHeaders = errors.New("安装目录里找不到头文件")
)

// EditorRequest 描述一次编辑器配置生成请求。
type EditorRequest struct {
	// Key 是组件标识，目前只支持 mingw。
	Key string
	// Version 为空时使用当前激活版本。
	Version string
	// EnvRoot 是环境根目录。
	EnvRoot string
	// Folder 是用户选中的目标文件夹（绝对路径）。
	Folder string
	// CreateExample 为 true 时创建练习项目。
	CreateExample bool
	// Component 是已经加载的组件清单；由 ui 层提供，避免这里再次读取目录。
	Component *component.Component
	// PathValue 为空时读取用户 PATH；测试或诊断可注入。
	PathValue string
}

// EditorResult 是生成结果。
type EditorResult struct {
	Folder   string
	Version  string
	GccPath  string
	Files    []string
	Backups  []string
	Warnings []string
	Example  bool
}

// PrepareEditorProject 为已安装的 C/C++ 编译器生成 VS Code 配置。
//
// 失败：参数非法、组件不支持、没有自管安装、缺少 gcc/g++、缺少头文件、写盘失败。
// 副作用：在用户选择的文件夹下写入 .vscode/ 与 build/；按需创建示例文件；
// 同名文件先备份为 .bak。不修改环境变量。
func PrepareEditorProject(ctx context.Context, req EditorRequest) (EditorResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := strings.TrimSpace(req.Key)
	if key == "" {
		return EditorResult{}, fmt.Errorf("%w：缺少组件名", ErrEditorRequest)
	}
	if req.Component == nil {
		return EditorResult{}, fmt.Errorf("缺少组件清单：%s", key)
	}
	if key != req.Component.Key {
		return EditorResult{}, fmt.Errorf("清单里是组件 %q，与请求的 %q 不一致", req.Component.Key, key)
	}
	if key != EditorComponentKey {
		return EditorResult{}, fmt.Errorf("%w：%s", ErrEditorUnsupported, key)
	}
	envRoot := strings.TrimSpace(req.EnvRoot)
	if envRoot == "" {
		return EditorResult{}, fmt.Errorf("%w：缺少环境根目录", ErrEditorRequest)
	}
	if strings.TrimSpace(req.Folder) == "" {
		return EditorResult{}, fmt.Errorf("%w：没有选择文件夹", ErrEditorRequest)
	}

	st, err := Detect(ctx, DetectRequest{
		Key:       key,
		EnvRoot:   envRoot,
		Component: req.Component,
		PathValue: req.PathValue,
	})
	if err != nil {
		return EditorResult{}, err
	}

	dir, version, err := chooseInstalledVersion(st, strings.TrimSpace(req.Version))
	if err != nil {
		return EditorResult{}, err
	}

	dirs := req.Component.Env.Path.Dirs
	gcc, err := install.LocateCommand(dir, dirs, "gcc")
	if err != nil {
		return EditorResult{}, fmt.Errorf("在 %s 里找不到 gcc：%w", dir, err)
	}
	gpp, err := install.LocateCommand(dir, dirs, "g++")
	if err != nil {
		return EditorResult{}, fmt.Errorf("在 %s 里找不到 g++，请重新安装 C/C++：%w", dir, err)
	}
	gdb, gdbErr := install.LocateCommand(dir, dirs, "gdb")
	if gdbErr != nil {
		// gdb 不是所有 MinGW 构建都包含；缺它只影响调试，不影响编译。
		gdb = ""
	}

	includes := findIncludeDirs(dir)
	if len(includes) == 0 {
		return EditorResult{}, fmt.Errorf("%w：%s（缺少 include/ 或 x86_64-w64-mingw32/include/）", ErrEditorHeaders, dir)
	}

	tc := editor.Toolchain{
		Version:          version,
		Root:             dir,
		Gcc:              gcc,
		Gpp:              gpp,
		Gdb:              gdb,
		IncludeDirs:      includes,
		Windows:          runtime.GOOS == "windows",
		ExeSuffix:        exeSuffix(),
		MIMode:           "gdb",
		IntelliSenseMode: intelliSenseMode(runtime.GOOS, runtime.GOARCH),
	}

	gen, err := editor.Generate(editor.Options{
		Folder:         req.Folder,
		Toolchain:      tc,
		CreateExample:  req.CreateExample,
		ForbiddenRoots: []string{envRoot},
	})
	if err != nil {
		return EditorResult{}, err
	}

	return EditorResult{
		Folder:   gen.Folder,
		Version:  gen.Version,
		GccPath:  gcc,
		Files:    gen.Files,
		Backups:  gen.Backups,
		Warnings: gen.Warnings,
		Example:  gen.Example,
	}, nil
}

// chooseInstalledVersion 选出要生成配置的安装目录。
func chooseInstalledVersion(st ComponentStatus, version string) (string, string, error) {
	if version != "" {
		for _, v := range st.Versions {
			if v.Version == version && v.Dir != "" {
				return v.Dir, v.Version, nil
			}
		}
		return "", "", fmt.Errorf("%w：%s %s", ErrNoManagedInstall, st.Key, version)
	}
	if st.ActiveDir != "" {
		return st.ActiveDir, st.ActiveVersion, nil
	}
	return "", "", fmt.Errorf("%w：%s（请先用 EnvReady 安装 C/C++）", ErrNoManagedInstall, st.Key)
}

// findIncludeDirs 返回实际存在的头文件目录。
func findIncludeDirs(root string) []string {
	candidates := []string{
		filepath.Join(root, "include"),
		filepath.Join(root, "x86_64-w64-mingw32", "include"),
	}
	if matches, err := filepath.Glob(filepath.Join(root, "lib", "gcc", "*", "*", "include")); err == nil {
		candidates = append(candidates, matches...)
	}

	seen := make(map[string]bool, len(candidates))
	out := make([]string, 0, len(candidates))
	for _, dir := range candidates {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		clean := filepath.Clean(dir)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

// exeSuffix 返回当前平台的可执行文件后缀。
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

// intelliSenseMode 返回 VS Code 的 IntelliSense 模式名。
func intelliSenseMode(goos, goarch string) string {
	arch := "x64"
	switch goarch {
	case "386":
		arch = "x86"
	case "arm64":
		arch = "arm64"
	}
	switch goos {
	case "windows":
		return "windows-gcc-" + arch
	case "darwin":
		return "macos-gcc-" + arch
	default:
		return "linux-gcc-" + arch
	}
}

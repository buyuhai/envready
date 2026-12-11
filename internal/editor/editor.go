// 本文件负责：为一个已经安装好的 C/C++ 编译器生成 VS Code 配置、可选的练习项目，
// 并把已存在的同名文件备份为 .bak。
// 边界：不下载、不安装、不改环境变量、不检测组件；编译器路径由调用方（app）解析后传入。
//
// 安全约束：
//   - 只写入用户通过原生目录选择器指定的文件夹；拒绝盘符根目录、Windows 系统目录、
//     环境根目录及其子目录；
//   - 只写固定文件名的文件；遇到同名文件先备份，绝不无提示覆盖；
//   - 练习项目要求目标文件夹为空，避免把示例代码混进用户已有工程。

package editor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

var (
	// ErrInvalidFolder 表示目标文件夹不存在、不是目录或路径不合法。
	ErrInvalidFolder = errors.New("目标文件夹不可用")
	// ErrFolderNotEmpty 表示创建练习项目时目标文件夹不是空的。
	ErrFolderNotEmpty = errors.New("练习项目需要一个空文件夹")
	// ErrForbiddenFolder 表示目标文件夹位于禁止写入的位置。
	ErrForbiddenFolder = errors.New("不能写入这个文件夹")
	// ErrInvalidToolchain 表示编译器路径信息不完整。
	ErrInvalidToolchain = errors.New("编译器信息不完整")
)

// Toolchain 描述一个已安装好的 C/C++ 编译器。
//
// 由 app 从清单与安装目录解析；editor 不负责猜测路径。
type Toolchain struct {
	// Version 是逻辑版本号，用于界面展示。
	Version string
	// Root 是编译器安装根目录（其下有 bin/ 与 include/）。
	Root string
	// Gcc 与 Gpp 是 gcc、g++ 的绝对路径。
	Gcc string
	Gpp string
	// Gdb 是 gdb 的绝对路径；为空表示这个安装不含调试器。
	Gdb string
	// IncludeDirs 是头文件目录（绝对路径），用于 IntelliSense。
	IncludeDirs []string
	// Windows 为 true 时生成 cmd 构建脚本与 Windows 终端设置。
	Windows bool
	// ExeSuffix 是可执行文件后缀；Windows 上为 ".exe"。
	ExeSuffix string
	// MIMode 是调试器类型，通常为 "gdb"。
	MIMode string
	// IntelliSenseMode 例如 "windows-gcc-x64"。
	IntelliSenseMode string
}

// Options 是一次生成请求。
type Options struct {
	// Folder 是用户选中的绝对路径。
	Folder string
	// Toolchain 是已解析的编译器。
	Toolchain Toolchain
	// CreateExample 为 true 时创建 hello.c / hello.cpp / README.txt；
	// 为 false 时只生成 .vscode 配置，适合用户已有的代码文件夹。
	CreateExample bool
	// ForbiddenRoots 是额外拒绝写入的目录（通常是环境根）。
	ForbiddenRoots []string
}

// Result 是一次生成的结果。
type Result struct {
	Folder   string
	Version  string
	Files    []string
	Backups  []string
	Warnings []string
	Example  bool
}

// Generate 生成配置并落盘。
//
// 失败：文件夹不合法、练习项目目录非空、编译器信息不完整、写盘失败。
// 副作用：在目标文件夹下创建 .vscode/ 与 build/；按需创建示例文件；
// 同名文件会被移动为 .bak（或 .bak.N）。
func Generate(opts Options) (Result, error) {
	tc := opts.Toolchain
	if tc.Windows && tc.ExeSuffix == "" {
		tc.ExeSuffix = ".exe"
	}
	if tc.MIMode == "" {
		tc.MIMode = "gdb"
	}
	if tc.IntelliSenseMode == "" {
		if tc.Windows {
			tc.IntelliSenseMode = "windows-gcc-x64"
		} else {
			tc.IntelliSenseMode = "linux-gcc-x64"
		}
	}
	if err := tc.validate(); err != nil {
		return Result{}, err
	}

	folder, err := prepareFolder(opts.Folder, opts.CreateExample, opts.ForbiddenRoots)
	if err != nil {
		return Result{}, err
	}

	files, warnings, err := renderFiles(tc, opts.CreateExample)
	if err != nil {
		return Result{}, err
	}

	if err := ensureBuildDir(folder); err != nil {
		return Result{}, err
	}

	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	res := Result{
		Folder:   folder,
		Version:  tc.Version,
		Files:    make([]string, 0, len(names)),
		Backups:  make([]string, 0),
		Warnings: warnings,
		Example:  opts.CreateExample,
	}
	for _, name := range names {
		f := files[name]
		backup, err := writeFile(folder, name, f.content, f.mode)
		if err != nil {
			return Result{}, err
		}
		res.Files = append(res.Files, filepath.ToSlash(name))
		if backup != "" {
			res.Backups = append(res.Backups, filepath.ToSlash(backup))
		}
	}
	return res, nil
}

// validate 检查编译器信息是否足以生成配置。
func (t Toolchain) validate() error {
	if strings.TrimSpace(t.Version) == "" || strings.TrimSpace(t.Root) == "" {
		return fmt.Errorf("%w：缺少版本或安装目录", ErrInvalidToolchain)
	}
	paths := []string{t.Root, t.Gcc, t.Gpp}
	if t.Gdb != "" {
		paths = append(paths, t.Gdb)
	}
	paths = append(paths, t.IncludeDirs...)
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("%w：存在空路径", ErrInvalidToolchain)
		}
		if !filepath.IsAbs(p) {
			return fmt.Errorf("%w：%s 不是绝对路径", ErrInvalidToolchain, p)
		}
		if strings.ContainsAny(p, "\"\r\n\x00") {
			return fmt.Errorf("%w：路径含不支持的字符", ErrInvalidToolchain)
		}
	}
	if len(t.IncludeDirs) == 0 {
		return fmt.Errorf("%w：缺少头文件目录", ErrInvalidToolchain)
	}
	return nil
}

// prepareFolder 解析并校验目标文件夹。
func prepareFolder(raw string, requireEmpty bool, forbidden []string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w：没有选择文件夹", ErrInvalidFolder)
	}
	if strings.ContainsRune(s, 0) {
		return "", fmt.Errorf("%w：路径含 NUL 字符", ErrInvalidFolder)
	}
	abs, err := filepath.Abs(s)
	if err != nil {
		return "", fmt.Errorf("%w：%v", ErrInvalidFolder, err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("%w：%v", ErrInvalidFolder, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("%w：%v", ErrInvalidFolder, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w：%s 不是文件夹", ErrInvalidFolder, resolved)
	}
	folder := filepath.Clean(resolved)
	if isRoot(folder) {
		return "", fmt.Errorf("%w：不能直接写入盘符根目录", ErrForbiddenFolder)
	}
	if root, ok := forbiddenHit(folder, forbidden); ok {
		return "", fmt.Errorf("%w：%s 位于 %s 之下", ErrForbiddenFolder, folder, root)
	}
	if runtime.GOOS == "windows" {
		if root, ok := forbiddenHit(folder, windowsSystemDirs()); ok {
			return "", fmt.Errorf("%w：%s 位于系统目录 %s 之下", ErrForbiddenFolder, folder, root)
		}
	}
	if requireEmpty {
		entries, err := os.ReadDir(folder)
		if err != nil {
			return "", fmt.Errorf("%w：%v", ErrInvalidFolder, err)
		}
		if len(entries) > 0 {
			return "", fmt.Errorf("%w：请选择一个空文件夹，或改用“为已有文件夹生成配置”", ErrFolderNotEmpty)
		}
	}
	return folder, nil
}

// isRoot 判断是否为盘符根（C:\）或文件系统根（/）。
func isRoot(p string) bool {
	vol := filepath.VolumeName(p)
	rest := strings.TrimPrefix(p, vol)
	rest = strings.Trim(rest, `/\`)
	return rest == ""
}

// forbiddenHit 返回第一个包含 folder 的禁止目录。
func forbiddenHit(folder string, roots []string) (string, bool) {
	for _, raw := range roots {
		root := strings.TrimSpace(raw)
		if root == "" {
			continue
		}
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		if samePath(folder, root) || pathUnder(folder, root) {
			return filepath.Clean(root), true
		}
	}
	return "", false
}

// windowsSystemDirs 返回不应写入的 Windows 系统目录。
func windowsSystemDirs() []string {
	var dirs []string
	for _, key := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			dirs = append(dirs, v)
		}
	}
	return dirs
}

// samePath 比较两个清理后的路径；Windows 忽略大小写。
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// pathUnder 判断 p 是否位于 root 之下（不含 root 本身）。
func pathUnder(p, root string) bool {
	prefix := filepath.Clean(root) + string(filepath.Separator)
	if runtime.GOOS == "windows" {
		return strings.HasPrefix(strings.ToLower(filepath.Clean(p)), strings.ToLower(prefix))
	}
	return strings.HasPrefix(filepath.Clean(p), prefix)
}

// ensureBuildDir 创建编译产物目录，并拒绝同名文件。
func ensureBuildDir(folder string) error {
	build := filepath.Join(folder, "build")
	if info, err := os.Stat(build); err == nil && !info.IsDir() {
		return fmt.Errorf("%w：%s 已存在且不是文件夹", ErrInvalidFolder, build)
	}
	if err := os.MkdirAll(build, 0o755); err != nil {
		return fmt.Errorf("创建 build 目录失败：%w", err)
	}
	return nil
}

// fileSpec 是一个待写入文件。
type fileSpec struct {
	content []byte
	mode    os.FileMode
}

// renderFiles 生成所有文件内容。返回的 warnings 会展示给用户。
func renderFiles(tc Toolchain, example bool) (map[string]fileSpec, []string, error) {
	files := make(map[string]fileSpec, 9)
	var warnings []string

	tasks, err := marshalJSON(renderTasks(tc))
	if err != nil {
		return nil, nil, err
	}
	files[".vscode/tasks.json"] = fileSpec{content: tasks, mode: 0o644}

	props, err := marshalJSON(renderCppProperties(tc))
	if err != nil {
		return nil, nil, err
	}
	files[".vscode/c_cpp_properties.json"] = fileSpec{content: props, mode: 0o644}

	settings, err := marshalJSON(renderSettings(tc))
	if err != nil {
		return nil, nil, err
	}
	files[".vscode/settings.json"] = fileSpec{content: settings, mode: 0o644}

	if tc.Gdb != "" {
		launch, err := marshalJSON(renderLaunch(tc))
		if err != nil {
			return nil, nil, err
		}
		files[".vscode/launch.json"] = fileSpec{content: launch, mode: 0o644}
	} else {
		warnings = append(warnings, "这个安装里没有 gdb，未生成调试配置；编译仍然可用。")
	}

	if tc.Windows {
		files[".vscode/build.cmd"] = fileSpec{content: []byte(renderBatch(tc)), mode: 0o644}
	} else {
		files[".vscode/build.sh"] = fileSpec{content: []byte(renderShell(tc)), mode: 0o755}
	}

	if example {
		files["hello.c"] = fileSpec{content: []byte(helloC), mode: 0o644}
		files["hello.cpp"] = fileSpec{content: []byte(helloCpp), mode: 0o644}
		files["README.txt"] = fileSpec{content: []byte(renderReadme(tc)), mode: 0o644}
	}
	return files, warnings, nil
}

// marshalJSON 用两空格缩进序列化配置，方便学生打开查看。
// 关闭 HTML 转义，避免大于号被编码成 Unicode 转义（例如终端设置里的 chcp 65001>nul）。
func marshalJSON(v interface{}) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("生成配置失败：%w", err)
	}
	return buf.Bytes(), nil
}

// taskFile 对应 .vscode/tasks.json。
type taskFile struct {
	Version string     `json:"version"`
	Tasks   []taskItem `json:"tasks"`
}

type taskItem struct {
	Label          string           `json:"label"`
	Type           string           `json:"type"`
	Command        string           `json:"command"`
	Group          taskGroup        `json:"group"`
	ProblemMatcher []string         `json:"problemMatcher"`
	Presentation   taskPresentation `json:"presentation"`
}

type taskGroup struct {
	Kind      string `json:"kind"`
	IsDefault bool   `json:"isDefault"`
}

type taskPresentation struct {
	Reveal string `json:"reveal"`
	Panel  string `json:"panel"`
	Clear  bool   `json:"clear"`
}

// renderTasks 生成唯一的默认编译任务：脚本按扩展名选择 gcc 或 g++。
func renderTasks(tc Toolchain) taskFile {
	script := "${workspaceFolder}/.vscode/build.sh"
	if tc.Windows {
		script = `${workspaceFolder}\.vscode\build.cmd`
	}
	return taskFile{
		Version: "2.0.0",
		Tasks: []taskItem{{
			Label:          "编译当前文件",
			Type:           "shell",
			Command:        `"` + script + `" "${file}"`,
			Group:          taskGroup{Kind: "build", IsDefault: true},
			ProblemMatcher: []string{"$gcc"},
			Presentation:   taskPresentation{Reveal: "always", Panel: "shared", Clear: true},
		}},
	}
}

// launchFile 对应 .vscode/launch.json。
type launchFile struct {
	Version        string        `json:"version"`
	Configurations []launchEntry `json:"configurations"`
}

type launchEntry struct {
	Name            string         `json:"name"`
	Type            string         `json:"type"`
	Request         string         `json:"request"`
	Program         string         `json:"program"`
	Args            []string       `json:"args"`
	StopAtEntry     bool           `json:"stopAtEntry"`
	Cwd             string         `json:"cwd"`
	Environment     []string       `json:"environment"`
	ExternalConsole bool           `json:"externalConsole"`
	MIMode          string         `json:"MIMode"`
	MIDebuggerPath  string         `json:"miDebuggerPath"`
	SetupCommands   []setupCommand `json:"setupCommands"`
	PreLaunchTask   string         `json:"preLaunchTask"`
}

type setupCommand struct {
	Description    string `json:"description"`
	Text           string `json:"text"`
	IgnoreFailures bool   `json:"ignoreFailures"`
}

// renderLaunch 生成运行/调试配置。
func renderLaunch(tc Toolchain) launchFile {
	return launchFile{
		Version: "0.2.0",
		Configurations: []launchEntry{{
			Name:            "运行 / 调试当前程序",
			Type:            "cppdbg",
			Request:         "launch",
			Program:         "${workspaceFolder}/build/${fileBasenameNoExtension}" + tc.ExeSuffix,
			Args:            []string{},
			StopAtEntry:     false,
			Cwd:             "${workspaceFolder}",
			Environment:     []string{},
			ExternalConsole: false,
			MIMode:          tc.MIMode,
			MIDebuggerPath:  filepath.ToSlash(tc.Gdb),
			SetupCommands: []setupCommand{{
				Description:    "为 gdb 启用整齐打印",
				Text:           "-enable-pretty-printing",
				IgnoreFailures: true,
			}},
			PreLaunchTask: "编译当前文件",
		}},
	}
}

// cppPropertiesFile 对应 .vscode/c_cpp_properties.json。
type cppPropertiesFile struct {
	Configurations []cppConfiguration `json:"configurations"`
	Version        int                `json:"version"`
}

type cppConfiguration struct {
	Name             string   `json:"name"`
	IncludePath      []string `json:"includePath"`
	Defines          []string `json:"defines"`
	CompilerPath     string   `json:"compilerPath"`
	CStandard        string   `json:"cStandard"`
	CppStandard      string   `json:"cppStandard"`
	IntelliSenseMode string   `json:"intelliSenseMode"`
}

// renderCppProperties 让编辑器的 IntelliSense 认识我们装的 MinGW 头文件。
func renderCppProperties(tc Toolchain) cppPropertiesFile {
	includes := make([]string, 0, len(tc.IncludeDirs)+1)
	for _, d := range tc.IncludeDirs {
		includes = append(includes, filepath.ToSlash(d))
	}
	includes = append(includes, "${workspaceFolder}/**")
	return cppPropertiesFile{
		Version: 4,
		Configurations: []cppConfiguration{{
			Name:             "EnvReady MinGW",
			IncludePath:      includes,
			Defines:          []string{},
			CompilerPath:     filepath.ToSlash(tc.Gcc),
			CStandard:        "c11",
			CppStandard:      "c++17",
			IntelliSenseMode: tc.IntelliSenseMode,
		}},
	}
}

// renderSettings 固定编码并（Windows 上）把工作区终端切到 UTF-8。
func renderSettings(tc Toolchain) map[string]interface{} {
	settings := map[string]interface{}{
		"files.encoding":          "utf8",
		"files.autoGuessEncoding": true,
	}
	if tc.Windows {
		settings["terminal.integrated.defaultProfile.windows"] = "EnvReady UTF-8"
		settings["terminal.integrated.profiles.windows"] = map[string]interface{}{
			"EnvReady UTF-8": map[string]interface{}{
				"path": "cmd.exe",
				"args": []string{"/K", "chcp 65001>nul"},
			},
		}
	}
	return settings
}

// renderBatch 生成 Windows 构建脚本：按扩展名选择 gcc / g++，产物放到项目的 build/。
func renderBatch(tc Toolchain) string {
	lines := []string{
		"@echo off",
		"setlocal",
		`if "%~1"=="" (`,
		"  echo Usage: build.cmd ^<source-file^>",
		"  exit /b 2",
		")",
		// %~dp0 是脚本所在的 .vscode\；..\build\ 即项目根下的 build\。
		`set "out=%~dp0..\build\%~n1.exe"`,
		`if /I "%~x1"==".cpp" goto cpp`,
		`if /I "%~x1"==".cc" goto cpp`,
		`if /I "%~x1"==".cxx" goto cpp`,
		batchPath(filepath.Clean(tc.Gcc)) + ` -fdiagnostics-color=always -g "%~1" -o "%out%"`,
		"exit /b %errorlevel%",
		":cpp",
		batchPath(filepath.Clean(tc.Gpp)) + ` -fdiagnostics-color=always -g "%~1" -o "%out%"`,
		"exit /b %errorlevel%",
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

// batchPath 给批处理参数加引号并转义百分号。
// 调用方负责传入清理过的路径；这里保留结尾分隔符，供拼接 %~n1 使用。
func batchPath(p string) string {
	p = strings.ReplaceAll(p, "%", "%%")
	return `"` + p + `"`
}

// renderShell 生成 POSIX 构建脚本（供 macOS/Linux 的同类组件复用），产物放到项目的 build/。
func renderShell(tc Toolchain) string {
	lines := []string{
		"#!/bin/sh",
		"set -eu",
		`if [ "$#" -lt 1 ]; then`,
		`  echo "Usage: build.sh <source-file>" >&2`,
		"  exit 2",
		"fi",
		`src="$1"`,
		"case \"$src\" in",
		"  *.cpp|*.cc|*.cxx) cc=" + shellQuote(filepath.ToSlash(filepath.Clean(tc.Gpp))) + " ;;",
		"  *) cc=" + shellQuote(filepath.ToSlash(filepath.Clean(tc.Gcc))) + " ;;",
		"esac",
		`name=$(basename "$src")`,
		`name=${name%.*}`,
		`here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)`,
		`out="$here/../build/$name"`,
		`exec "$cc" -fdiagnostics-color=always -g "$src" -o "$out"`,
	}
	return strings.Join(lines, "\n") + "\n"
}

// shellQuote 用单引号包裹 shell 参数。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// writeFile 原子写入一个文件；目标已存在时先备份。
//
// 返回被备份文件的相对路径（没有备份时为空）。
func writeFile(root, rel string, content []byte, mode os.FileMode) (string, error) {
	target := filepath.Join(root, filepath.FromSlash(rel))
	parent := filepath.Dir(target)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", fmt.Errorf("创建目录 %s 失败：%w", parent, err)
	}
	if info, err := os.Lstat(target); err == nil && info.IsDir() {
		return "", fmt.Errorf("%w：%s 是文件夹，无法写入同名配置", ErrInvalidFolder, target)
	}

	tmp, err := os.CreateTemp(parent, ".envready-*.tmp")
	if err != nil {
		return "", fmt.Errorf("写入 %s 失败：%w", rel, err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("写入 %s 失败：%w", rel, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("写入 %s 失败：%w", rel, err)
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return "", fmt.Errorf("设置 %s 权限失败：%w", rel, err)
	}

	backup := ""
	if _, err := os.Lstat(target); err == nil {
		backup, err = nextBackup(target)
		if err != nil {
			return "", err
		}
		if err := os.Rename(target, backup); err != nil {
			return "", fmt.Errorf("备份 %s 失败：%w", target, err)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("检查 %s 失败：%w", target, err)
	}

	if err := os.Rename(tmpName, target); err != nil {
		if backup != "" {
			if restoreErr := os.Rename(backup, target); restoreErr != nil {
				return "", fmt.Errorf("写入 %s 失败：%w（原文件已备份为 %s，恢复失败：%v）", rel, err, backup, restoreErr)
			}
		}
		return "", fmt.Errorf("写入 %s 失败：%w", rel, err)
	}
	if backup == "" {
		return "", nil
	}
	relBackup, err := filepath.Rel(root, backup)
	if err != nil {
		return filepath.Base(backup), nil
	}
	return relBackup, nil
}

// nextBackup 返回可用的备份文件名：.bak、.bak.1、.bak.2 …
func nextBackup(target string) (string, error) {
	candidate := target + ".bak"
	if _, err := os.Lstat(candidate); os.IsNotExist(err) {
		return candidate, nil
	}
	for i := 1; i < 100; i++ {
		candidate = fmt.Sprintf("%s.bak.%d", target, i)
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("备份 %s 失败：同目录已有过多 .bak 文件", target)
}

// helloC 是 C 语言示例。
const helloC = `#include <stdio.h>

int main(void) {
    // 如果终端里的中文显示为乱码，先执行 chcp 65001 再运行程序。
    printf("你好，EnvReady！\n");
    return 0;
}
`

// helloCpp 是 C++ 示例。
const helloCpp = `#include <iostream>

int main() {
    // 如果终端里的中文显示为乱码，先执行 chcp 65001 再运行程序。
    std::cout << "你好，EnvReady！" << std::endl;
    return 0;
}
`

// renderReadme 生成练习项目的说明。
func renderReadme(tc Toolchain) string {
	out := "build/hello"
	if tc.Windows {
		out = "build/hello.exe"
	}
	return fmt.Sprintf(`EnvReady C/C++ 练习项目
========================

编译器版本：%s
gcc：%s
g++：%s

怎么用
------

1. 在 VS Code 里选择“文件 → 打开文件夹”，打开本文件夹。
2. 打开 hello.c（C 语言）或 hello.cpp（C++）。
3. 按 %s 编译，产物在 %s。
4. 按 %s 运行或调试。

说明
----

- 配置文件里的编译器路径是绝对路径，不依赖环境变量，所以不用重启 VS Code。
- 编辑器需要安装 C/C++ 扩展（ms-vscode.cpptools）才能获得调试与代码提示。
- 如果中文显示为乱码，是 Windows 命令行编码问题，不影响程序逻辑；
  可以先执行 chcp 65001 再运行。
- 如果某个命令突然不能用了，可能是安全软件误删了编译器文件，
  请回到 EnvReady 重新验证安装。
`, tc.Version, filepath.ToSlash(tc.Gcc), filepath.ToSlash(tc.Gpp), "Ctrl+Shift+B", out, "F5")
}

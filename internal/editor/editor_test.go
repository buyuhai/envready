package editor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testToolchain(t *testing.T) Toolchain {
	t.Helper()
	root := t.TempDir()
	return Toolchain{
		Version:          "16.2.0",
		Root:             root,
		Gcc:              filepath.Join(root, "bin", "gcc.exe"),
		Gpp:              filepath.Join(root, "bin", "g++.exe"),
		Gdb:              filepath.Join(root, "bin", "gdb.exe"),
		IncludeDirs:      []string{filepath.Join(root, "include")},
		Windows:          true,
		ExeSuffix:        ".exe",
		MIMode:           "gdb",
		IntelliSenseMode: "windows-gcc-x64",
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", path, err)
	}
	return string(raw)
}

func assertJSON(t *testing.T, path string) {
	t.Helper()
	if !json.Valid([]byte(readFile(t, path))) {
		t.Fatalf("%s 不是合法 JSON", path)
	}
}

func TestGenerateExample(t *testing.T) {
	tc := testToolchain(t)
	folder := t.TempDir()

	res, err := Generate(Options{Folder: folder, Toolchain: tc, CreateExample: true})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if !res.Example {
		t.Fatal("结果应标记为练习项目")
	}
	if res.Version != tc.Version {
		t.Fatalf("版本 = %q，期望 %q", res.Version, tc.Version)
	}

	want := []string{
		".vscode/tasks.json",
		".vscode/launch.json",
		".vscode/c_cpp_properties.json",
		".vscode/settings.json",
		".vscode/build.cmd",
		"hello.c",
		"hello.cpp",
		"README.txt",
	}
	for _, rel := range want {
		p := filepath.Join(folder, filepath.FromSlash(rel))
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s 未生成：%v", rel, err)
		}
	}
	if len(res.Backups) != 0 {
		t.Fatalf("空文件夹不应产生备份：%v", res.Backups)
	}
	if info, err := os.Stat(filepath.Join(folder, "build")); err != nil || !info.IsDir() {
		t.Fatalf("build 目录未创建：%v", err)
	}

	for _, rel := range []string{".vscode/tasks.json", ".vscode/launch.json", ".vscode/c_cpp_properties.json", ".vscode/settings.json"} {
		assertJSON(t, filepath.Join(folder, filepath.FromSlash(rel)))
	}

	tasks := readFile(t, filepath.Join(folder, ".vscode", "tasks.json"))
	if !strings.Contains(tasks, "编译当前文件") || !strings.Contains(tasks, "build.cmd") {
		t.Fatalf("tasks.json 内容不符合预期：%s", tasks)
	}
	script := readFile(t, filepath.Join(folder, ".vscode", "build.cmd"))
	if !strings.Contains(script, tc.Gcc) || !strings.Contains(script, tc.Gpp) {
		t.Fatalf("build.cmd 未包含编译器路径：%s", script)
	}
	if !strings.Contains(script, `%~n1.exe`) || strings.Contains(script, `%%~n1`) {
		t.Fatalf("build.cmd 的输出文件名占位符被错误转义：%s", script)
	}
	props := readFile(t, filepath.Join(folder, ".vscode", "c_cpp_properties.json"))
	if !strings.Contains(props, filepath.ToSlash(tc.Gcc)) {
		t.Fatalf("c_cpp_properties.json 未包含 gcc 路径：%s", props)
	}
	launch := readFile(t, filepath.Join(folder, ".vscode", "launch.json"))
	if !strings.Contains(launch, filepath.ToSlash(tc.Gdb)) || !strings.Contains(launch, ".exe") {
		t.Fatalf("launch.json 内容不符合预期：%s", launch)
	}
	readme := readFile(t, filepath.Join(folder, "README.txt"))
	if !strings.Contains(readme, tc.Version) {
		t.Fatalf("README 未包含版本号：%s", readme)
	}
}

func TestGenerateExistingKeepsUserFilesAndBacksUp(t *testing.T) {
	tc := testToolchain(t)
	folder := t.TempDir()

	main := filepath.Join(folder, "main.c")
	if err := os.WriteFile(main, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vscode := filepath.Join(folder, ".vscode")
	if err := os.MkdirAll(vscode, 0o755); err != nil {
		t.Fatal(err)
	}
	tasks := filepath.Join(vscode, "tasks.json")
	if err := os.WriteFile(tasks, []byte("old tasks"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Generate(Options{Folder: folder, Toolchain: tc, CreateExample: false})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if res.Example {
		t.Fatal("不应标记为练习项目")
	}
	if readFile(t, tasks) == "old tasks" {
		t.Fatal("tasks.json 未被覆盖")
	}
	if got := readFile(t, tasks+".bak"); got != "old tasks" {
		t.Fatalf("备份内容 = %q，期望 old tasks", got)
	}
	if readFile(t, main) == "" {
		t.Fatal("用户已有文件被清空")
	}
	if _, err := os.Stat(filepath.Join(folder, "hello.c")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("已有文件夹模式不应创建示例代码")
	}
	if len(res.Backups) != 1 || !strings.Contains(filepath.ToSlash(res.Backups[0]), "tasks.json.bak") {
		t.Fatalf("备份列表 = %v", res.Backups)
	}
}

func TestGenerateExampleRequiresEmptyFolder(t *testing.T) {
	tc := testToolchain(t)
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "existing.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Generate(Options{Folder: folder, Toolchain: tc, CreateExample: true})
	if !errors.Is(err, ErrFolderNotEmpty) {
		t.Fatalf("错误 = %v，期望 ErrFolderNotEmpty", err)
	}
}

func TestGenerateRejectsForbiddenFolder(t *testing.T) {
	tc := testToolchain(t)
	parent := t.TempDir()
	folder := filepath.Join(parent, "project")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Generate(Options{
		Folder:         folder,
		Toolchain:      tc,
		ForbiddenRoots: []string{parent},
	})
	if !errors.Is(err, ErrForbiddenFolder) {
		t.Fatalf("错误 = %v，期望 ErrForbiddenFolder", err)
	}
}

func TestGenerateRejectsRoot(t *testing.T) {
	tc := testToolchain(t)
	root := string(filepath.Separator)
	if runtime.GOOS == "windows" {
		root = filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	}
	_, err := Generate(Options{Folder: root, Toolchain: tc, CreateExample: true})
	if !errors.Is(err, ErrForbiddenFolder) {
		t.Fatalf("错误 = %v，期望 ErrForbiddenFolder", err)
	}
}

func TestGenerateWithoutGdb(t *testing.T) {
	tc := testToolchain(t)
	tc.Gdb = ""
	folder := t.TempDir()

	res, err := Generate(Options{Folder: folder, Toolchain: tc, CreateExample: true})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("缺少 gdb 时应给出警告")
	}
	if _, err := os.Stat(filepath.Join(folder, ".vscode", "launch.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("缺少 gdb 时不应生成 launch.json")
	}
	if _, err := os.Stat(filepath.Join(folder, ".vscode", "tasks.json")); err != nil {
		t.Fatalf("tasks.json 仍应生成：%v", err)
	}
}

func TestGeneratePOSIX(t *testing.T) {
	tc := testToolchain(t)
	tc.Windows = false
	tc.ExeSuffix = ""
	tc.Gcc = filepath.Join(tc.Root, "bin", "gcc")
	tc.Gpp = filepath.Join(tc.Root, "bin", "g++")
	tc.Gdb = filepath.Join(tc.Root, "bin", "gdb")
	tc.IntelliSenseMode = "linux-gcc-x64"
	folder := t.TempDir()

	res, err := Generate(Options{Folder: folder, Toolchain: tc, CreateExample: true})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	script := filepath.Join(folder, ".vscode", "build.sh")
	info, err := os.Stat(script)
	if err != nil {
		t.Fatalf("build.sh 未生成：%v", err)
	}
	if info.Mode().Perm()&0o111 == 0 && runtime.GOOS != "windows" {
		t.Fatalf("build.sh 没有执行权限：%v", info.Mode())
	}
	if _, err := os.Stat(filepath.Join(folder, ".vscode", "build.cmd")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("POSIX 不应生成 build.cmd")
	}
	tasks := readFile(t, filepath.Join(folder, ".vscode", "tasks.json"))
	if !strings.Contains(tasks, "build.sh") {
		t.Fatalf("tasks.json 未指向 build.sh：%s", tasks)
	}
	launch := readFile(t, filepath.Join(folder, ".vscode", "launch.json"))
	if strings.Contains(launch, ".exe") {
		t.Fatalf("POSIX 产物不应带 .exe：%s", launch)
	}
	settings := readFile(t, filepath.Join(folder, ".vscode", "settings.json"))
	if strings.Contains(settings, "terminal.integrated") {
		t.Fatalf("POSIX 设置不应包含 Windows 终端配置：%s", settings)
	}
	if len(res.Files) == 0 {
		t.Fatal("文件列表为空")
	}
}

func TestGenerateUsesIncrementingBackupSuffix(t *testing.T) {
	tc := testToolchain(t)
	folder := t.TempDir()
	vscode := filepath.Join(folder, ".vscode")
	if err := os.MkdirAll(vscode, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(vscode, "tasks.json")
	for _, p := range []string{target, target + ".bak"} {
		if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	res, err := Generate(Options{Folder: folder, Toolchain: tc})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if _, err := os.Stat(target + ".bak.1"); err != nil {
		t.Fatalf("未生成 .bak.1：%v", err)
	}
	if len(res.Backups) != 1 || !strings.Contains(res.Backups[0], ".bak.1") {
		t.Fatalf("备份列表 = %v", res.Backups)
	}
}

func TestGenerateInvalidToolchain(t *testing.T) {
	tc := testToolchain(t)
	tc.Gcc = ""
	_, err := Generate(Options{Folder: t.TempDir(), Toolchain: tc})
	if !errors.Is(err, ErrInvalidToolchain) {
		t.Fatalf("错误 = %v，期望 ErrInvalidToolchain", err)
	}
}

func TestGenerateRejectsVSCodeFile(t *testing.T) {
	tc := testToolchain(t)
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, ".vscode"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(Options{Folder: folder, Toolchain: tc}); err == nil {
		t.Fatal(".vscode 是文件时应失败")
	}
}

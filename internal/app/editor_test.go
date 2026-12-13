package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/buyuhai/envready/internal/component"
)

func exeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func writeTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testMingwComponent() *component.Component {
	return &component.Component{
		Key: "mingw",
		Env: component.EnvSpec{
			Path: component.PathSpec{Dirs: []string{"bin"}},
		},
		Versions: []component.Version{{
			Version: "16.2.0",
			Platforms: map[string]component.Platform{
				component.PlatformKey(runtime.GOOS, runtime.GOARCH): {InstallKind: component.InstallArchive},
			},
			Verify: &component.Verify{Command: "gcc"},
		}},
	}
}

// newFakeMingw 创建一个只含关键文件的假安装，避免测试依赖真实编译器。
func newFakeMingw(t *testing.T, version string) (envRoot, dir string, comp *component.Component) {
	t.Helper()
	envRoot = t.TempDir()
	dir = filepath.Join(envRoot, "mingw", version)
	for _, name := range []string{"gcc", "g++", "gdb"} {
		writeTestFile(t, filepath.Join(dir, "bin", exeName(name)))
	}
	if err := os.MkdirAll(filepath.Join(dir, "include"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "x86_64-w64-mingw32", "include"), 0o755); err != nil {
		t.Fatal(err)
	}
	comp = testMingwComponent()
	comp.Versions[0].Version = version
	return envRoot, dir, comp
}

func TestPrepareEditorProjectCreatesExample(t *testing.T) {
	envRoot, dir, comp := newFakeMingw(t, "16.2.0")
	folder := t.TempDir()

	res, err := PrepareEditorProject(context.Background(), EditorRequest{
		Key:           "mingw",
		Version:       "16.2.0",
		EnvRoot:       envRoot,
		Folder:        folder,
		CreateExample: true,
		Component:     comp,
	})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if res.Version != "16.2.0" {
		t.Fatalf("版本 = %q", res.Version)
	}
	if !strings.HasPrefix(res.GccPath, dir) {
		t.Fatalf("gcc 路径 = %q，应位于 %q 下", res.GccPath, dir)
	}
	if !res.Example || len(res.Files) != 8 {
		t.Fatalf("示例文件数 = %d，example=%v", len(res.Files), res.Example)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("不应有警告：%v", res.Warnings)
	}
	script := ".vscode/build.sh"
	if runtime.GOOS == "windows" {
		script = ".vscode/build.cmd"
	}
	for _, rel := range []string{"hello.c", "hello.cpp", ".vscode/tasks.json", script} {
		if _, err := os.Stat(filepath.Join(folder, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s 未生成：%v", rel, err)
		}
	}
}

func TestPrepareEditorProjectUsesRequestedVersion(t *testing.T) {
	envRoot, _, comp := newFakeMingw(t, "16.2.0")
	for _, name := range []string{"gcc", "g++"} {
		writeTestFile(t, filepath.Join(envRoot, "mingw", "15.0.0", "bin", exeName(name)))
	}
	if err := os.MkdirAll(filepath.Join(envRoot, "mingw", "15.0.0", "include"), 0o755); err != nil {
		t.Fatal(err)
	}
	comp.Versions = append(comp.Versions, component.Version{
		Version: "15.0.0",
		Platforms: map[string]component.Platform{
			component.PlatformKey(runtime.GOOS, runtime.GOARCH): {InstallKind: component.InstallArchive},
		},
		Verify: &component.Verify{Command: "gcc"},
	})

	res, err := PrepareEditorProject(context.Background(), EditorRequest{
		Key:           "mingw",
		Version:       "15.0.0",
		EnvRoot:       envRoot,
		Folder:        t.TempDir(),
		CreateExample: false,
		Component:     comp,
	})
	if err != nil {
		t.Fatalf("生成失败：%v", err)
	}
	if res.Version != "15.0.0" {
		t.Fatalf("版本 = %q，期望 15.0.0", res.Version)
	}
}

func TestPrepareEditorProjectNoManagedInstall(t *testing.T) {
	_, err := PrepareEditorProject(context.Background(), EditorRequest{
		Key:       "mingw",
		EnvRoot:   t.TempDir(),
		Folder:    t.TempDir(),
		Component: testMingwComponent(),
	})
	if !errors.Is(err, ErrNoManagedInstall) {
		t.Fatalf("错误 = %v，期望 ErrNoManagedInstall", err)
	}
}

func TestPrepareEditorProjectUnsupportedComponent(t *testing.T) {
	comp := testMingwComponent()
	comp.Key = "python"
	_, err := PrepareEditorProject(context.Background(), EditorRequest{
		Key:       "python",
		EnvRoot:   t.TempDir(),
		Folder:    t.TempDir(),
		Component: comp,
	})
	if !errors.Is(err, ErrEditorUnsupported) {
		t.Fatalf("错误 = %v，期望 ErrEditorUnsupported", err)
	}
}

func TestPrepareEditorProjectMissingGpp(t *testing.T) {
	envRoot, dir, comp := newFakeMingw(t, "16.2.0")
	if err := os.Remove(filepath.Join(dir, "bin", exeName("g++"))); err != nil {
		t.Fatal(err)
	}
	_, err := PrepareEditorProject(context.Background(), EditorRequest{
		Key:       "mingw",
		EnvRoot:   envRoot,
		Folder:    t.TempDir(),
		Component: comp,
	})
	if err == nil || !strings.Contains(err.Error(), "g++") {
		t.Fatalf("错误 = %v，期望缺少 g++", err)
	}
}

func TestPrepareEditorProjectMissingHeaders(t *testing.T) {
	envRoot, dir, comp := newFakeMingw(t, "16.2.0")
	if err := os.RemoveAll(filepath.Join(dir, "include")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "x86_64-w64-mingw32", "include")); err != nil {
		t.Fatal(err)
	}
	_, err := PrepareEditorProject(context.Background(), EditorRequest{
		Key:       "mingw",
		EnvRoot:   envRoot,
		Folder:    t.TempDir(),
		Component: comp,
	})
	if !errors.Is(err, ErrEditorHeaders) {
		t.Fatalf("错误 = %v，期望 ErrEditorHeaders", err)
	}
}

func TestPrepareEditorProjectExternalOnly(t *testing.T) {
	external := t.TempDir()
	writeTestFile(t, filepath.Join(external, exeName("gcc")))

	_, err := PrepareEditorProject(context.Background(), EditorRequest{
		Key:       "mingw",
		EnvRoot:   t.TempDir(),
		Folder:    t.TempDir(),
		Component: testMingwComponent(),
		PathValue: external,
	})
	if !errors.Is(err, ErrNoManagedInstall) {
		t.Fatalf("错误 = %v，期望 ErrNoManagedInstall", err)
	}
}

func TestPrepareEditorProjectMissingRequestFields(t *testing.T) {
	comp := testMingwComponent()
	cases := []struct {
		name string
		req  EditorRequest
	}{
		{name: "缺少 key", req: EditorRequest{EnvRoot: t.TempDir(), Folder: t.TempDir(), Component: comp}},
		{name: "缺少清单", req: EditorRequest{Key: "mingw", EnvRoot: t.TempDir(), Folder: t.TempDir()}},
		{name: "缺少环境根", req: EditorRequest{Key: "mingw", Folder: t.TempDir(), Component: comp}},
		{name: "缺少文件夹", req: EditorRequest{Key: "mingw", EnvRoot: t.TempDir(), Component: comp}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := PrepareEditorProject(context.Background(), tc.req); err == nil {
				t.Fatal("期望失败")
			}
		})
	}
}

func TestChooseEditorInstall(t *testing.T) {
	st := ComponentStatus{
		Key:           "mingw",
		ActiveVersion: "16.2.0",
		ActiveDir:     "/envs/16.2.0",
		Versions: []VersionStatus{
			{Version: "16.2.0", Dir: "/envs/16.2.0"},
			{Version: "15.0.0", Dir: "/envs/15.0.0"},
		},
	}
	dir, version, err := chooseInstalledVersion(st, "")
	if err != nil || dir != "/envs/16.2.0" || version != "16.2.0" {
		t.Fatalf("激活版本 = %q %q %v", dir, version, err)
	}
	dir, version, err = chooseInstalledVersion(st, "15.0.0")
	if err != nil || dir != "/envs/15.0.0" || version != "15.0.0" {
		t.Fatalf("指定版本 = %q %q %v", dir, version, err)
	}
	if _, _, err := chooseInstalledVersion(st, "14.0.0"); !errors.Is(err, ErrNoManagedInstall) {
		t.Fatalf("未知版本错误 = %v", err)
	}
}

func TestIntelliSenseMode(t *testing.T) {
	cases := map[[2]string]string{
		{"windows", "amd64"}: "windows-gcc-x64",
		{"windows", "386"}:   "windows-gcc-x86",
		{"windows", "arm64"}: "windows-gcc-arm64",
		{"darwin", "arm64"}:  "macos-gcc-arm64",
		{"linux", "amd64"}:   "linux-gcc-x64",
	}
	for in, want := range cases {
		if got := intelliSenseMode(in[0], in[1]); got != want {
			t.Errorf("intelliSenseMode(%q, %q) = %q，期望 %q", in[0], in[1], got, want)
		}
	}
}

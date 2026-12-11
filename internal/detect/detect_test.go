// 本文件负责：组件状态检测的单元测试。
// 全部在临时环境根中构造目录、安装记录、命令文件与 PATH，不触碰真实用户环境。

package detect

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/install"
)

// testComponent 返回一个当前平台可用的组件定义。
func testComponent() *component.Component {
	platformKey := component.PlatformKey(runtime.GOOS, runtime.GOARCH)
	return &component.Component{
		Key:         "demo",
		Name:        "Demo",
		Env:         component.EnvSpec{Path: component.PathSpec{Dirs: []string{"bin"}}},
		Recommended: "1.0.0",
		Versions: []component.Version{
			{
				Version: "1.0.0",
				Platforms: map[string]component.Platform{
					platformKey: {InstallKind: component.InstallArchive},
				},
				Verify: &component.Verify{Command: "tool"},
			},
		},
	}
}

// writeVersion 构造一个版本目录，可选写入命令与安装记录。
func writeVersion(t *testing.T, envRoot, version string, verified, withCommand bool) string {
	t.Helper()
	dir := filepath.Join(envRoot, "demo", version)
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatalf("创建版本目录失败：%v", err)
	}
	if withCommand {
		if err := os.WriteFile(filepath.Join(bin, commandName()), []byte("x"), 0o755); err != nil {
			t.Fatalf("写入命令失败：%v", err)
		}
	}
	if verified {
		if err := install.WriteRecord(dir, install.Record{
			Key:         "demo",
			Version:     version,
			Verified:    true,
			InstalledAt: time.Now().UTC(),
		}); err != nil {
			t.Fatalf("写入安装记录失败：%v", err)
		}
	}
	return dir
}

// commandName 返回命令在当前平台上的文件名。
func commandName() string {
	if runtime.GOOS == "windows" {
		return "tool.exe"
	}
	return "tool"
}

// emptyPath 返回一个不含任何命令的 PATH 值，避免测试读到真实环境。
func emptyPath(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

// writeActive 写入 .active.json。
func writeActive(t *testing.T, envRoot, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(envRoot, ".active.json"), []byte(body), 0o644); err != nil {
		t.Fatalf("写入激活记录失败：%v", err)
	}
}

// TestDetectNotInstalled 空环境根应为未安装。
func TestDetectNotInstalled(t *testing.T) {
	res, err := Detect(context.Background(), Request{
		Key:       "demo",
		EnvRoot:   t.TempDir(),
		Component: testComponent(),
		PathValue: emptyPath(t),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateNotInstalled || len(res.Versions) != 0 {
		t.Errorf("结果不符：%+v", res)
	}
}

// TestDetectReady 安装记录已验证且关键命令存在 -> 已装可用。
func TestDetectReady(t *testing.T) {
	envRoot := t.TempDir()
	writeVersion(t, envRoot, "1.0.0", true, true)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, Component: testComponent(), PathValue: emptyPath(t),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateReady {
		t.Fatalf("State = %q，期望 %q", res.State, StateReady)
	}
	if len(res.Versions) != 1 || res.Versions[0].State != StateReady || !res.Versions[0].Verified {
		t.Errorf("版本状态不符：%+v", res.Versions)
	}
	if res.ActiveVersion != "1.0.0" || !res.Versions[0].Active {
		t.Errorf("激活版本不符：active=%q versions=%+v", res.ActiveVersion, res.Versions)
	}
}

// TestDetectUnverified 目录存在但无安装记录 -> 已装待验证。
func TestDetectUnverified(t *testing.T) {
	envRoot := t.TempDir()
	writeVersion(t, envRoot, "1.0.0", false, true)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, Component: testComponent(), PathValue: emptyPath(t),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateUnverified {
		t.Errorf("State = %q，期望 %q", res.State, StateUnverified)
	}
}

// TestDetectBrokenMissingCommand 有记录但关键命令缺失 -> 有问题。
func TestDetectBrokenMissingCommand(t *testing.T) {
	envRoot := t.TempDir()
	writeVersion(t, envRoot, "1.0.0", true, false)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, Component: testComponent(), PathValue: emptyPath(t),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateBroken {
		t.Errorf("State = %q，期望 %q", res.State, StateBroken)
	}
	if !containsNote(res.Notes, "缺少关键命令") {
		t.Errorf("缺少关键命令的说明：%v", res.Notes)
	}
}

// TestDetectBasicWithoutSpec 不提供组件定义时只做基础检测，不做命令检查。
func TestDetectBasicWithoutSpec(t *testing.T) {
	envRoot := t.TempDir()
	writeVersion(t, envRoot, "1.0.0", true, false)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, PathValue: emptyPath(t),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateReady {
		t.Errorf("基础检测应依据安装记录判为 ready，得到 %q", res.State)
	}
}

// TestDetectActiveByPath PATH 指向版本子目录时应识别为激活版本。
func TestDetectActiveByPath(t *testing.T) {
	envRoot := t.TempDir()
	dir := writeVersion(t, envRoot, "1.0.0", true, true)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, Component: testComponent(),
		PathValue: filepath.Join(dir, "bin"),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.ActiveVersion != "1.0.0" || !res.Versions[0].Active {
		t.Errorf("激活版本不符：%+v", res)
	}
}

// TestDetectActiveByFile .active.json 优先于 PATH。
func TestDetectActiveByFile(t *testing.T) {
	envRoot := t.TempDir()
	dir := writeVersion(t, envRoot, "1.0.0", true, true)
	writeActive(t, envRoot, `{"demo":"1.0.0"}`)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, Component: testComponent(),
		PathValue: filepath.Join(dir, "bin"),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.ActiveVersion != "1.0.0" || !res.Versions[0].Active {
		t.Errorf("激活版本不符：%+v", res)
	}
}

// TestDetectActiveMissing 激活记录指向不存在的版本 -> 有问题。
func TestDetectActiveMissing(t *testing.T) {
	envRoot := t.TempDir()
	writeVersion(t, envRoot, "1.0.0", true, true)
	writeActive(t, envRoot, `{"demo":"9.9.9"}`)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, Component: testComponent(), PathValue: emptyPath(t),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateBroken {
		t.Errorf("State = %q，期望 %q", res.State, StateBroken)
	}
	if res.ActiveVersion != "9.9.9" {
		t.Errorf("应保留记录里的激活版本，得到 %q", res.ActiveVersion)
	}
	if !containsNote(res.Notes, "激活记录指向的版本不存在") {
		t.Errorf("缺少说明：%v", res.Notes)
	}
}

// TestDetectBrokenPath PATH 指向环境根下不存在的目录 -> 有问题。
func TestDetectBrokenPath(t *testing.T) {
	envRoot := t.TempDir()
	writeVersion(t, envRoot, "1.0.0", true, true)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, Component: testComponent(),
		PathValue: filepath.Join(envRoot, "demo", "9.9.9", "bin"),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateBroken {
		t.Errorf("State = %q，期望 %q", res.State, StateBroken)
	}
	if !containsNote(res.Notes, "PATH 指向不存在的环境目录") {
		t.Errorf("缺少说明：%v", res.Notes)
	}
}

// TestDetectExternal 没有自管版本但 PATH 中有命令 -> 已装待验证。
func TestDetectExternal(t *testing.T) {
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, commandName()), []byte("x"), 0o755); err != nil {
		t.Fatalf("写入外部命令失败：%v", err)
	}

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: t.TempDir(), Component: testComponent(), PathValue: external,
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateUnverified || res.ExternalPath == "" {
		t.Errorf("外部命令检测不符：%+v", res)
	}
	if !containsNote(res.Notes, "系统里已有") {
		t.Errorf("缺少说明：%v", res.Notes)
	}
}

// TestDetectExternalSkippedUnsupported 当前平台不支持的组件不应做外部命令匹配。
func TestDetectExternalSkippedUnsupported(t *testing.T) {
	external := t.TempDir()
	if err := os.WriteFile(filepath.Join(external, commandName()), []byte("x"), 0o755); err != nil {
		t.Fatalf("写入外部命令失败：%v", err)
	}

	spec := testComponent()
	spec.Versions[0].Platforms = map[string]component.Platform{}

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: t.TempDir(), Component: spec, PathValue: external,
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateNotInstalled || res.ExternalPath != "" {
		t.Errorf("不支持平台不应匹配外部命令：%+v", res)
	}
}

// TestDetectMultiVersion 多版本共存时优先报告可用的版本。
func TestDetectMultiVersion(t *testing.T) {
	envRoot := t.TempDir()
	writeVersion(t, envRoot, "1.0.0", true, true)
	writeVersion(t, envRoot, "2.0.0", false, true)

	res, err := Detect(context.Background(), Request{
		Key: "demo", EnvRoot: envRoot, Component: testComponent(), PathValue: emptyPath(t),
	})
	if err != nil {
		t.Fatalf("Detect 失败：%v", err)
	}
	if res.State != StateReady {
		t.Errorf("State = %q，期望 %q", res.State, StateReady)
	}
	if len(res.Versions) != 2 {
		t.Errorf("版本数 = %d，期望 2", len(res.Versions))
	}
}

// TestDetectInvalid 参数校验。
func TestDetectInvalid(t *testing.T) {
	if _, err := Detect(context.Background(), Request{EnvRoot: t.TempDir()}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("缺少 key 应返回 ErrInvalidRequest，得到 %v", err)
	}
	if _, err := Detect(context.Background(), Request{Key: "demo"}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("缺少 EnvRoot 应返回 ErrInvalidRequest，得到 %v", err)
	}
}

// containsNote 判断说明里是否包含某个片段。
func containsNote(notes []string, want string) bool {
	for _, n := range notes {
		if strings.Contains(n, want) {
			return true
		}
	}
	return false
}

package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/install"
)

func TestVerifyInstalled(t *testing.T) {
	envRoot, dir, comp := newFakeMingw(t, "16.2.0")
	comp.Versions[0].Verify.Parse = `\(GCC\) (\d+\.\d+\.\d+)`
	runner := func(context.Context, string, ...string) ([]byte, error) {
		return []byte("gcc (GCC) 16.2.0\n"), nil
	}

	res, err := VerifyInstalled(context.Background(), VerifyRequest{
		Key:       "mingw",
		EnvRoot:   envRoot,
		Component: comp,
		Runner:    runner,
	})
	if err != nil {
		t.Fatalf("VerifyInstalled 失败：%v", err)
	}
	if res.Dir != dir || res.Version != "16.2.0" || res.VerifyVersion != "16.2.0" {
		t.Fatalf("结果不符：%+v", res)
	}
	if !strings.Contains(res.Output, "GCC") {
		t.Fatalf("输出 = %q", res.Output)
	}
	if res.SmokeChecked {
		t.Fatal("没有声明 smoke 时不应标记为已冒烟")
	}
}

func TestVerifyInstalledWithSmoke(t *testing.T) {
	envRoot, _, comp := newFakeMingw(t, "16.2.0")
	comp.Versions[0].Verify.Smoke = &component.Smoke{
		Files: []component.SmokeFile{{Name: "main.c", Content: "int main(void){return 0;}"}},
		Args:  []string{"-o", "{dir}/main.exe", "{dir}/main.c"},
		Run:   "main.exe",
	}
	var calls int
	runner := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		calls++
		if strings.Contains(name, "main.exe") {
			return []byte("ok"), nil
		}
		return []byte("gcc (GCC) 16.2.0\n"), nil
	}

	res, err := VerifyInstalled(context.Background(), VerifyRequest{
		Key:       "mingw",
		EnvRoot:   envRoot,
		Component: comp,
		Runner:    runner,
	})
	if err != nil {
		t.Fatalf("VerifyInstalled 失败：%v", err)
	}
	if !res.SmokeChecked {
		t.Fatal("声明 smoke 后应标记为已冒烟")
	}
	if calls < 2 {
		t.Fatalf("冒烟应至少调用两次命令，实际 %d", calls)
	}
}

func TestVerifyInstalledFailures(t *testing.T) {
	envRoot, _, comp := newFakeMingw(t, "16.2.0")
	failing := func(context.Context, string, ...string) ([]byte, error) {
		return []byte("boom"), errors.New("执行失败")
	}
	if _, err := VerifyInstalled(context.Background(), VerifyRequest{
		Key:       "mingw",
		EnvRoot:   envRoot,
		Component: comp,
		Runner:    failing,
	}); err == nil {
		t.Fatal("自检失败应返回错误")
	}

	if _, err := VerifyInstalled(context.Background(), VerifyRequest{
		Key:       "mingw",
		EnvRoot:   t.TempDir(),
		Component: comp,
		Runner:    failing,
	}); !errors.Is(err, ErrNoManagedInstall) {
		t.Fatalf("没有安装时应返回 ErrNoManagedInstall，得到 %v", err)
	}

	if _, err := VerifyInstalled(context.Background(), VerifyRequest{
		EnvRoot:   envRoot,
		Component: comp,
	}); !errors.Is(err, ErrVerifyRequest) {
		t.Fatalf("缺少 key 时应返回 ErrVerifyRequest，得到 %v", err)
	}

	noVerify := testMingwComponent()
	noVerify.Versions[0].Verify = nil
	if _, err := VerifyInstalled(context.Background(), VerifyRequest{
		Key:       "mingw",
		EnvRoot:   envRoot,
		Component: noVerify,
		Runner:    install.Runner(failing),
	}); !errors.Is(err, ErrVerifyUnavailable) {
		t.Fatalf("缺少 verify 时应返回 ErrVerifyUnavailable，得到 %v", err)
	}
}

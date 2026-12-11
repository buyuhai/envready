// 本文件负责：ui 服务的任务生命周期、事件与参数边界测试。
// 全部使用注入的假安装器，不联网、不写环境变量、不依赖 Wails 运行时。

package ui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/buyuhai/envready/internal/app"
)

// capturedEvent 是测试中收集到的一次事件。
type capturedEvent struct {
	name string
	data interface{}
}

// newTestService 构造一个带事件收集器的服务。
func newTestService(t *testing.T, install installFunc) (*Service, *Controller, chan capturedEvent) {
	t.Helper()
	svc, ctrl, err := NewService(Config{
		ManifestSource: "test-manifest.json",
		EnvRoot:        t.TempDir(),
		Downloads:      t.TempDir(),
		BackupDir:      t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewService 失败：%v", err)
	}
	svc.core.install = install

	events := make(chan capturedEvent, 16)
	ctrl.AttachEmitter(func(name string, data ...interface{}) {
		var payload interface{}
		if len(data) > 0 {
			payload = data[0]
		}
		events <- capturedEvent{name: name, data: payload}
	})
	return svc, ctrl, events
}

// waitEvent 等待一个事件，超时即失败。
func waitEvent(t *testing.T, events <-chan capturedEvent) capturedEvent {
	t.Helper()
	select {
	case ev := <-events:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("等待事件超时")
		return capturedEvent{}
	}
}

// fakeInstallOK 是一个立即成功的假安装器。
func fakeInstallOK(_ context.Context, req app.InstallRequest) (app.InstallResult, error) {
	return app.InstallResult{Component: req.Key, Version: "1.0.0"}, nil
}

// TestServiceOnlyExposesFrontendAPI 防止把内部生命周期方法暴露给前端。
// Wails 会绑定 Service 的所有导出方法，因此这份清单就是前端实际能调用的 API。
func TestServiceOnlyExposesFrontendAPI(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	typ := reflect.TypeOf(svc)
	got := make([]string, 0, typ.NumMethod())
	for i := 0; i < typ.NumMethod(); i++ {
		got = append(got, typ.Method(i).Name)
	}
	want := []string{"CancelInstall", "CurrentTask", "StartInstall", "Version"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Service 导出方法 = %v，期望 %v（内部方法请放到 Controller）", got, want)
	}
}

// TestVersion 版本号来自构建注入，至少不应为空。
func TestVersion(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	if got := svc.Version(); got == "" {
		t.Error("Version() 不应为空")
	}
}

// TestStartInstallEmitsProgressAndDone 正常路径：进度按顺序上报，最后发出完成事件。
func TestStartInstallEmitsProgressAndDone(t *testing.T) {
	requests := make(chan app.InstallRequest, 1)
	fake := func(_ context.Context, req app.InstallRequest) (app.InstallResult, error) {
		requests <- req
		if req.Progress == nil {
			return app.InstallResult{}, errors.New("缺少进度回调")
		}
		req.Progress(app.Progress{Downloaded: 10, Total: 100})
		req.Progress(app.Progress{Downloaded: 100, Total: 100})
		return app.InstallResult{
			Component:     "python",
			Version:       "3.12.4",
			Dir:           "/envs/python/3.12.4",
			Verified:      true,
			VerifyVersion: "3.12.4",
			EnvChanged:    true,
			BackupFile:    "/backup/x.json",
			PostNotes:     []string{"note"},
		}, nil
	}

	svc, _, events := newTestService(t, fake)
	info, err := svc.StartInstall(InstallOptions{Key: "python", Version: "3.12.4", Force: true})
	if err != nil {
		t.Fatalf("StartInstall 失败：%v", err)
	}
	if info.ID == "" || info.Key != "python" || info.Version != "3.12.4" {
		t.Fatalf("任务信息不符：%+v", info)
	}

	req := <-requests
	if req.Key != "python" || req.Version != "3.12.4" || !req.Force {
		t.Errorf("传给 app 的参数不符：%+v", req)
	}
	if req.EnvRoot != svc.core.cfg.EnvRoot || req.ManifestSource != "test-manifest.json" {
		t.Errorf("配置没有正确注入：%+v", req)
	}

	first := waitEvent(t, events)
	if first.name != EventProgress {
		t.Fatalf("第一个事件 = %q，期望 %q", first.name, EventProgress)
	}
	p, ok := first.data.(Progress)
	if !ok {
		t.Fatalf("进度载荷类型 = %T", first.data)
	}
	if p.TaskID != info.ID || p.Downloaded != 10 || p.Total != 100 {
		t.Errorf("进度载荷不符：%+v", p)
	}

	second := waitEvent(t, events)
	p2, ok := second.data.(Progress)
	if second.name != EventProgress || !ok || p2.Downloaded != 100 {
		t.Fatalf("第二个进度事件不符：%q %+v", second.name, second.data)
	}

	last := waitEvent(t, events)
	if last.name != EventDone {
		t.Fatalf("最后一个事件 = %q，期望 %q", last.name, EventDone)
	}
	done, ok := last.data.(Done)
	if !ok {
		t.Fatalf("完成载荷类型 = %T", last.data)
	}
	if done.TaskID != info.ID || done.Result.Key != "python" || done.Result.Version != "3.12.4" {
		t.Errorf("完成载荷不符：%+v", done)
	}
	if !done.Result.Verified || !done.Result.EnvChanged || len(done.Result.PostNotes) != 1 {
		t.Errorf("结果字段丢失：%+v", done.Result)
	}

	if state := svc.CurrentTask(); state.Active {
		t.Errorf("任务结束后 CurrentTask 仍为活跃：%+v", state)
	}
}

// TestStartInstallBusyAndCancel 忙时拒绝第二个任务；取消后发出取消事件且状态复位。
func TestStartInstallBusyAndCancel(t *testing.T) {
	started := make(chan struct{})
	fake := func(ctx context.Context, _ app.InstallRequest) (app.InstallResult, error) {
		close(started)
		<-ctx.Done()
		return app.InstallResult{}, ctx.Err()
	}

	svc, _, events := newTestService(t, fake)
	info, err := svc.StartInstall(InstallOptions{Key: "mingw"})
	if err != nil {
		t.Fatalf("StartInstall 失败：%v", err)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("假安装器没有启动")
	}

	if _, err := svc.StartInstall(InstallOptions{Key: "python"}); !errors.Is(err, ErrBusy) {
		t.Errorf("忙时应返回 ErrBusy，得到 %v", err)
	}
	if state := svc.CurrentTask(); !state.Active || state.Key != "mingw" {
		t.Errorf("CurrentTask 不符：%+v", state)
	}

	if err := svc.CancelInstall("wrong-id"); err == nil {
		t.Error("取消错误的编号应报错")
	}
	if err := svc.CancelInstall(info.ID); err != nil {
		t.Fatalf("取消失败：%v", err)
	}

	ev := waitEvent(t, events)
	if ev.name != EventCancelled {
		t.Fatalf("事件 = %q，期望 %q", ev.name, EventCancelled)
	}
	c, ok := ev.data.(Cancelled)
	if !ok || c.TaskID != info.ID || c.Key != "mingw" {
		t.Errorf("取消载荷不符：%+v", ev.data)
	}

	if state := svc.CurrentTask(); state.Active {
		t.Errorf("取消后 CurrentTask 仍为活跃：%+v", state)
	}
	// 已结束的任务再次取消应当是幂等的
	if err := svc.CancelInstall(info.ID); err != nil {
		t.Errorf("重复取消应幂等，得到 %v", err)
	}
}

// TestShutdownCancelsActive 关停时取消正在进行的任务。
func TestShutdownCancelsActive(t *testing.T) {
	started := make(chan struct{})
	fake := func(ctx context.Context, _ app.InstallRequest) (app.InstallResult, error) {
		close(started)
		<-ctx.Done()
		return app.InstallResult{}, ctx.Err()
	}

	svc, ctrl, events := newTestService(t, fake)
	if _, err := svc.StartInstall(InstallOptions{Key: "python"}); err != nil {
		t.Fatalf("StartInstall 失败：%v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("假安装器没有启动")
	}

	ctrl.Shutdown()

	ev := waitEvent(t, events)
	if ev.name != EventCancelled {
		t.Fatalf("事件 = %q，期望 %q", ev.name, EventCancelled)
	}
}

// TestStartInstallValidation 覆盖参数与装配校验。
func TestStartInstallValidation(t *testing.T) {
	t.Run("缺少 EnvRoot", func(t *testing.T) {
		if _, _, err := NewService(Config{Downloads: t.TempDir(), BackupDir: t.TempDir()}); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("期望 ErrInvalidOptions，得到 %v", err)
		}
	})

	t.Run("缺少组件名", func(t *testing.T) {
		svc, _, _ := newTestService(t, fakeInstallOK)
		if _, err := svc.StartInstall(InstallOptions{Key: "  "}); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("期望 ErrInvalidOptions，得到 %v", err)
		}
	})

	t.Run("事件通道未就绪", func(t *testing.T) {
		svc, _, err := NewService(Config{
			ManifestSource: "m.json",
			EnvRoot:        t.TempDir(),
			Downloads:      t.TempDir(),
			BackupDir:      t.TempDir(),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.StartInstall(InstallOptions{Key: "python"}); !errors.Is(err, ErrNotReady) {
			t.Errorf("期望 ErrNotReady，得到 %v", err)
		}
	})

	t.Run("清单未配置", func(t *testing.T) {
		svc, ctrl, err := NewService(Config{
			EnvRoot:   t.TempDir(),
			Downloads: t.TempDir(),
			BackupDir: t.TempDir(),
		})
		if err != nil {
			t.Fatal(err)
		}
		ctrl.AttachEmitter(func(string, ...interface{}) {})
		if _, err := svc.StartInstall(InstallOptions{Key: "python"}); !errors.Is(err, ErrNotConfigured) {
			t.Errorf("期望 ErrNotConfigured，得到 %v", err)
		}
	})

	t.Run("取消缺少编号", func(t *testing.T) {
		svc, _, _ := newTestService(t, fakeInstallOK)
		if err := svc.CancelInstall(" "); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("期望 ErrInvalidOptions，得到 %v", err)
		}
	})
}

// TestPanicBecomesFailure 后台 panic 必须转为失败事件，而不是让进程退出。
func TestPanicBecomesFailure(t *testing.T) {
	fake := func(context.Context, app.InstallRequest) (app.InstallResult, error) {
		panic("boom")
	}

	svc, _, events := newTestService(t, fake)
	if _, err := svc.StartInstall(InstallOptions{Key: "python"}); err != nil {
		t.Fatalf("StartInstall 失败：%v", err)
	}

	ev := waitEvent(t, events)
	if ev.name != EventFailed {
		t.Fatalf("事件 = %q，期望 %q", ev.name, EventFailed)
	}
	f, ok := ev.data.(Failure)
	if !ok {
		t.Fatalf("失败载荷类型 = %T", ev.data)
	}
	if !strings.Contains(f.Message, "内部错误") || !strings.Contains(f.Message, "boom") {
		t.Errorf("失败信息不完整：%q", f.Message)
	}
	if state := svc.CurrentTask(); state.Active {
		t.Errorf("panic 后 CurrentTask 仍为活跃：%+v", state)
	}
}

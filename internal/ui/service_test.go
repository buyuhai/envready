// 本文件负责：ui 服务的目录、任务生命周期、事件与参数边界测试。
// 目录测试使用内置示例清单；安装全部使用注入的假安装器，不联网、不写环境变量。

package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/buyuhai/envready/internal/app"
	"github.com/buyuhai/envready/internal/install"
)

// capturedEvent 是测试中收集到的一次事件。
type capturedEvent struct {
	name string
	data interface{}
}

// installCall 记录假安装器收到的参数。
type installCall struct {
	req app.InstallRequest
	raw []byte
}

// newTestService 构造一个带事件收集器的服务（空环境根）。
func newTestService(t *testing.T, installFn installFunc) (*Service, *Controller, chan capturedEvent) {
	t.Helper()
	return newTestServiceWithRoot(t, t.TempDir(), installFn)
}

// newTestServiceWithRoot 使用指定环境根构造服务；PATH 注入空目录，避免读到真实命令。
func newTestServiceWithRoot(t *testing.T, envRoot string, installFn installFunc) (*Service, *Controller, chan capturedEvent) {
	t.Helper()
	svc, ctrl, err := NewService(Config{
		IndexSource:  "", // 空 = 内置示例清单
		EnvRoot:      envRoot,
		Downloads:    t.TempDir(),
		BackupDir:    t.TempDir(),
		LogsDir:      t.TempDir(),
		SettingsPath: filepath.Join(t.TempDir(), "settings.json"),
		PathValue:    t.TempDir(),
	})
	if err != nil {
		t.Fatalf("NewService 失败：%v", err)
	}
	svc.core.install = installFn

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
func fakeInstallOK(_ context.Context, req app.InstallRequest, raw []byte) (app.InstallResult, error) {
	if len(raw) == 0 {
		return app.InstallResult{}, errors.New("组件清单为空")
	}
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
	want := []string{"Backups", "CancelInstall", "CurrentTask", "Diagnostics", "Environment", "GetComponent", "History", "ListComponents", "PrepareEditorProject", "RemoveVersion", "RestoreBackup", "SaveSettings", "Settings", "StartInstall", "VerifyInstall", "Version", "Versions"}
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

// TestEnvironment 返回桌面壳注入的环境根。
func TestEnvironment(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	if got := svc.Environment().EnvRoot; got != svc.core.cfg.EnvRoot {
		t.Errorf("Environment().EnvRoot = %q, 期望 %q", got, svc.core.cfg.EnvRoot)
	}
}

// TestListComponentsAndGetComponent 内置示例清单能列出组件并读取详情。
func TestListComponentsAndGetComponent(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)

	view, err := svc.ListComponents()
	if err != nil {
		t.Fatalf("ListComponents 失败：%v", err)
	}
	if view.Source.Kind != "embedded" || !view.Source.IsExample || view.Source.Note == "" {
		t.Errorf("内置来源说明不符：%+v", view.Source)
	}
	if len(view.Categories) != 2 {
		t.Errorf("分类数 = %d，期望 2", len(view.Categories))
	}
	if len(view.Components) != 2 {
		t.Fatalf("组件数 = %d，期望 2", len(view.Components))
	}
	if view.Components[0].Key != "mingw" || len(view.Components[0].Aliases) == 0 {
		t.Errorf("组件卡片不符：%+v", view.Components[0])
	}

	detail, err := svc.GetComponent("mingw")
	if err != nil {
		t.Fatalf("GetComponent 失败：%v", err)
	}
	if detail.Key != "mingw" || detail.Name == "" {
		t.Errorf("组件详情不符：%+v", detail)
	}
	if detail.OfficialPage == "" || detail.License == "" {
		t.Errorf("来源/许可证信息缺失：%+v", detail)
	}
	if !detail.RequiresSpaceFreePath {
		t.Error("MinGW 示例应声明路径不能含空格")
	}
	if len(detail.Versions) != 1 {
		t.Fatalf("版本数 = %d，期望 1", len(detail.Versions))
	}
	if !detail.Versions[0].Recommended {
		t.Error("唯一版本应标记为推荐")
	}
	wantSupported := runtime.GOOS == "windows" && runtime.GOARCH == "amd64"
	if detail.Versions[0].Supported != wantSupported {
		t.Errorf("平台支持 = %v，期望 %v", detail.Versions[0].Supported, wantSupported)
	}
	if wantSupported && detail.Versions[0].SizeBytes <= 0 {
		t.Errorf("支持的平台应带有体积：%+v", detail.Versions[0])
	}
	if detail.Versions[0].VerifyCommand != "gcc" {
		t.Errorf("下一步命令 = %q，期望 gcc", detail.Versions[0].VerifyCommand)
	}
	if !reflect.DeepEqual(detail.Versions[0].VerifyArgs, []string{"--version"}) {
		t.Errorf("下一步参数 = %v，期望 [--version]", detail.Versions[0].VerifyArgs)
	}
	if view.Components[0].Status != string(app.StateNotInstalled) {
		t.Errorf("空环境根下卡片状态应为 notInstalled，得到 %q", view.Components[0].Status)
	}
	if detail.Status.State != string(app.StateNotInstalled) || len(detail.Status.Versions) != 0 {
		t.Errorf("空环境根下详情状态不符：%+v", detail.Status)
	}

	if _, err := svc.GetComponent("missing"); !errors.Is(err, app.ErrComponentNotFound) {
		t.Errorf("不存在的组件应返回 ErrComponentNotFound，得到 %v", err)
	}
	if _, err := svc.GetComponent("  "); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("空组件名应返回 ErrInvalidOptions，得到 %v", err)
	}
}

// TestListComponentsReflectsInstalledState 环境根里的真实安装会让卡片与详情显示 ready。
func TestListComponentsReflectsInstalledState(t *testing.T) {
	envRoot := t.TempDir()
	dir := filepath.Join(envRoot, "mingw", "16.2.0")
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatalf("创建版本目录失败：%v", err)
	}
	command := "gcc"
	if runtime.GOOS == "windows" {
		command = "gcc.exe"
	}
	if err := os.WriteFile(filepath.Join(bin, command), []byte("x"), 0o755); err != nil {
		t.Fatalf("写入命令失败：%v", err)
	}
	if err := install.WriteRecord(dir, install.Record{
		Key:         "mingw",
		Version:     "16.2.0",
		Verified:    true,
		InstalledAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("写入安装记录失败：%v", err)
	}

	svc, _, _ := newTestServiceWithRoot(t, envRoot, fakeInstallOK)

	view, err := svc.ListComponents()
	if err != nil {
		t.Fatalf("ListComponents 失败：%v", err)
	}
	var card *ComponentCard
	for i := range view.Components {
		if view.Components[i].Key == "mingw" {
			card = &view.Components[i]
			break
		}
	}
	if card == nil {
		t.Fatal("列表里找不到 mingw")
	}
	if card.Status != string(app.StateReady) || card.ActiveVersion != "16.2.0" || card.InstalledVersions != 1 {
		t.Errorf("mingw 卡片状态不符：%+v", *card)
	}

	detail, err := svc.GetComponent("mingw")
	if err != nil {
		t.Fatalf("GetComponent 失败：%v", err)
	}
	if detail.Status.State != string(app.StateReady) || len(detail.Status.Versions) != 1 {
		t.Fatalf("详情状态不符：%+v", detail.Status)
	}
	if !detail.Status.Versions[0].Verified || !detail.Status.Versions[0].Active {
		t.Errorf("版本状态不符：%+v", detail.Status.Versions[0])
	}
}

// TestStartInstallEmitsProgressAndDone 正常路径：目录解析出的清单被交给安装器，进度与完成事件按序上报。
func TestStartInstallEmitsProgressAndDone(t *testing.T) {
	calls := make(chan installCall, 1)
	fake := func(_ context.Context, req app.InstallRequest, raw []byte) (app.InstallResult, error) {
		calls <- installCall{req: req, raw: raw}
		if req.Progress == nil {
			return app.InstallResult{}, errors.New("缺少进度回调")
		}
		req.Progress(app.Progress{Downloaded: 10, Total: 100})
		req.Progress(app.Progress{Downloaded: 100, Total: 100})
		return app.InstallResult{
			Component:     "mingw",
			Version:       "16.2.0",
			Dir:           "/envs/mingw/16.2.0",
			Verified:      true,
			VerifyVersion: "16.2.0",
			EnvChanged:    true,
			BackupFile:    "/backup/x.json",
			PostNotes:     []string{"note"},
		}, nil
	}

	svc, _, events := newTestService(t, fake)
	info, err := svc.StartInstall(InstallOptions{Key: "mingw", Version: "16.2.0", Force: true})
	if err != nil {
		t.Fatalf("StartInstall 失败：%v", err)
	}
	if info.ID == "" || info.Key != "mingw" || info.Version != "16.2.0" {
		t.Fatalf("任务信息不符：%+v", info)
	}

	call := <-calls
	if call.req.Key != "mingw" || call.req.Version != "16.2.0" || !call.req.Force {
		t.Errorf("传给 app 的参数不符：%+v", call.req)
	}
	if call.req.EnvRoot != svc.core.cfg.EnvRoot || call.req.ManifestSource != "" {
		t.Errorf("配置没有正确注入：%+v", call.req)
	}
	if len(call.raw) == 0 {
		t.Error("安装器应收到底目录解析出的原始清单")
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
	if done.TaskID != info.ID || done.Key != "mingw" || done.Result.Key != "mingw" || done.Result.Version != "16.2.0" {
		t.Errorf("完成载荷不符：%+v", done)
	}
	if !done.Result.Verified || !done.Result.EnvChanged || len(done.Result.PostNotes) != 1 {
		t.Errorf("结果字段丢失：%+v", done.Result)
	}

	if state := svc.CurrentTask(); state.Active {
		t.Errorf("任务结束后 CurrentTask 仍为活跃：%+v", state)
	}
}

// TestStartInstallEmitsPhaseEvents 下载/解压/自检阶段按顺序上报。
func TestStartInstallEmitsPhaseEvents(t *testing.T) {
	fake := func(_ context.Context, req app.InstallRequest, _ []byte) (app.InstallResult, error) {
		req.OnPhase(app.PhaseDownload)
		req.OnPhase(app.PhaseExtract)
		req.OnPhase(app.PhaseVerify)
		return app.InstallResult{Component: req.Key, Version: "1.0.0"}, nil
	}

	svc, _, events := newTestService(t, fake)
	if _, err := svc.StartInstall(InstallOptions{Key: "mingw"}); err != nil {
		t.Fatalf("StartInstall 失败：%v", err)
	}

	for _, want := range []string{
		string(app.PhaseDownload), string(app.PhaseExtract), string(app.PhaseVerify),
	} {
		ev := waitEvent(t, events)
		if ev.name != EventPhase {
			t.Fatalf("事件 = %q，期望 %q", ev.name, EventPhase)
		}
		p, ok := ev.data.(PhaseEvent)
		if !ok || p.Phase != want {
			t.Fatalf("阶段载荷 = %+v，期望 %q", ev.data, want)
		}
	}

	last := waitEvent(t, events)
	if last.name != EventDone {
		t.Fatalf("最后事件 = %q，期望 %q", last.name, EventDone)
	}
}

// TestStartInstallBusyAndCancel 忙时拒绝第二个任务；取消后发出取消事件且状态复位。
func TestStartInstallBusyAndCancel(t *testing.T) {
	started := make(chan struct{})
	fake := func(ctx context.Context, _ app.InstallRequest, _ []byte) (app.InstallResult, error) {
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
	if !ok || c.TaskID != info.ID || c.Key != "mingw" || c.Phase != string(app.PhasePrepare) {
		t.Errorf("取消载荷不符：%+v", ev.data)
	}

	if state := svc.CurrentTask(); state.Active {
		t.Errorf("取消后 CurrentTask 仍为活跃：%+v", state)
	}
	if err := svc.CancelInstall(info.ID); err != nil {
		t.Errorf("重复取消应幂等，得到 %v", err)
	}
}

// TestShutdownCancelsActive 关停时取消正在进行的任务。
func TestShutdownCancelsActive(t *testing.T) {
	started := make(chan struct{})
	fake := func(ctx context.Context, _ app.InstallRequest, _ []byte) (app.InstallResult, error) {
		close(started)
		<-ctx.Done()
		return app.InstallResult{}, ctx.Err()
	}

	svc, ctrl, events := newTestService(t, fake)
	if _, err := svc.StartInstall(InstallOptions{Key: "mingw"}); err != nil {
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

// TestStartInstallValidation 覆盖参数、目录与装配校验。
func TestStartInstallValidation(t *testing.T) {
	t.Run("缺少 EnvRoot", func(t *testing.T) {
		if _, _, err := NewService(Config{
			Downloads:    t.TempDir(),
			BackupDir:    t.TempDir(),
			LogsDir:      t.TempDir(),
			SettingsPath: filepath.Join(t.TempDir(), "settings.json"),
		}); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("期望 ErrInvalidOptions，得到 %v", err)
		}
	})

	t.Run("缺少 LogsDir", func(t *testing.T) {
		if _, _, err := NewService(Config{
			EnvRoot:      t.TempDir(),
			Downloads:    t.TempDir(),
			BackupDir:    t.TempDir(),
			SettingsPath: filepath.Join(t.TempDir(), "settings.json"),
		}); !errors.Is(err, ErrInvalidOptions) {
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
			EnvRoot:      t.TempDir(),
			Downloads:    t.TempDir(),
			BackupDir:    t.TempDir(),
			LogsDir:      t.TempDir(),
			SettingsPath: filepath.Join(t.TempDir(), "settings.json"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.StartInstall(InstallOptions{Key: "mingw"}); !errors.Is(err, ErrNotReady) {
			t.Errorf("期望 ErrNotReady，得到 %v", err)
		}
	})

	t.Run("组件不存在", func(t *testing.T) {
		svc, _, _ := newTestService(t, fakeInstallOK)
		if _, err := svc.StartInstall(InstallOptions{Key: "missing"}); !errors.Is(err, app.ErrComponentNotFound) {
			t.Errorf("期望 ErrComponentNotFound，得到 %v", err)
		}
		if state := svc.CurrentTask(); state.Active {
			t.Errorf("目录失败后不应留下活跃任务：%+v", state)
		}
	})

	t.Run("索引加载失败", func(t *testing.T) {
		svc, ctrl, err := NewService(Config{
			IndexSource:  filepath.Join(t.TempDir(), "missing.json"),
			EnvRoot:      t.TempDir(),
			Downloads:    t.TempDir(),
			BackupDir:    t.TempDir(),
			LogsDir:      t.TempDir(),
			SettingsPath: filepath.Join(t.TempDir(), "settings.json"),
		})
		if err != nil {
			t.Fatal(err)
		}
		ctrl.AttachEmitter(func(string, ...interface{}) {})
		if _, err := svc.StartInstall(InstallOptions{Key: "mingw"}); err == nil {
			t.Error("索引不可读时 StartInstall 应报错")
		}
		if _, err := svc.ListComponents(); err == nil {
			t.Error("索引不可读时 ListComponents 应报错")
		}
		if state := svc.CurrentTask(); state.Active {
			t.Errorf("目录失败后不应留下活跃任务：%+v", state)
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
	fake := func(context.Context, app.InstallRequest, []byte) (app.InstallResult, error) {
		panic("boom")
	}

	svc, _, events := newTestService(t, fake)
	if _, err := svc.StartInstall(InstallOptions{Key: "mingw"}); err != nil {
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
	if f.Phase != string(app.PhasePrepare) {
		t.Errorf("失败阶段 = %q，期望 prepare", f.Phase)
	}
	if state := svc.CurrentTask(); state.Active {
		t.Errorf("panic 后 CurrentTask 仍为活跃：%+v", state)
	}
}

// uiExeName 返回当前平台的测试可执行文件名。
func uiExeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// fakeMingwRoot 创建一个只含关键文件的 MinGW 安装，供编辑器配置测试使用。
func fakeMingwRoot(t *testing.T) string {
	t.Helper()
	envRoot := t.TempDir()
	dir := filepath.Join(envRoot, "mingw", "16.2.0")
	for _, name := range []string{"gcc", "g++", "gdb"} {
		p := filepath.Join(dir, "bin", uiExeName(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "include"), 0o755); err != nil {
		t.Fatal(err)
	}
	return envRoot
}

// TestPrepareEditorProject 生成练习项目并返回可展示的结果。
func TestPrepareEditorProject(t *testing.T) {
	envRoot := fakeMingwRoot(t)
	svc, _, _ := newTestServiceWithRoot(t, envRoot, fakeInstallOK)
	folder := t.TempDir()

	res, err := svc.PrepareEditorProject(EditorProjectOptions{
		Key:           "mingw",
		Version:       "16.2.0",
		Folder:        folder,
		CreateExample: true,
	})
	if err != nil {
		t.Fatalf("PrepareEditorProject 失败：%v", err)
	}
	if res.Folder == "" || res.Version != "16.2.0" {
		t.Fatalf("结果不符：%+v", res)
	}
	if !res.Example || len(res.Files) != 8 {
		t.Fatalf("文件数 = %d，example=%v", len(res.Files), res.Example)
	}
	script := ".vscode/build.sh"
	if runtime.GOOS == "windows" {
		script = ".vscode/build.cmd"
	}
	for _, rel := range []string{".vscode/tasks.json", script, "hello.c", "hello.cpp"} {
		if _, err := os.Stat(filepath.Join(folder, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s 未生成：%v", rel, err)
		}
	}
}

// TestPrepareEditorProjectExistingBacksUp 已有文件必须备份而不是覆盖。
func TestPrepareEditorProjectExistingBacksUp(t *testing.T) {
	envRoot := fakeMingwRoot(t)
	svc, _, _ := newTestServiceWithRoot(t, envRoot, fakeInstallOK)
	folder := t.TempDir()

	vscode := filepath.Join(folder, ".vscode")
	if err := os.MkdirAll(vscode, 0o755); err != nil {
		t.Fatal(err)
	}
	tasks := filepath.Join(vscode, "tasks.json")
	if err := os.WriteFile(tasks, []byte("old tasks"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := svc.PrepareEditorProject(EditorProjectOptions{
		Key:    "mingw",
		Folder: folder,
	})
	if err != nil {
		t.Fatalf("PrepareEditorProject 失败：%v", err)
	}
	if len(res.Backups) != 1 {
		t.Fatalf("备份数 = %d，期望 1", len(res.Backups))
	}
	raw, err := os.ReadFile(tasks + ".bak")
	if err != nil {
		t.Fatalf("读取备份失败：%v", err)
	}
	if string(raw) != "old tasks" {
		t.Fatalf("备份内容 = %q", raw)
	}
}

// TestPrepareEditorProjectNoInstall 没有自管安装时应给出明确错误。
func TestPrepareEditorProjectNoInstall(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	_, err := svc.PrepareEditorProject(EditorProjectOptions{
		Key:    "mingw",
		Folder: t.TempDir(),
	})
	if !errors.Is(err, app.ErrNoManagedInstall) {
		t.Fatalf("错误 = %v，期望 ErrNoManagedInstall", err)
	}
}

// TestPrepareEditorProjectUnsupported 首期只支持 C/C++。
func TestPrepareEditorProjectUnsupported(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	_, err := svc.PrepareEditorProject(EditorProjectOptions{
		Key:    "python",
		Folder: t.TempDir(),
	})
	if !errors.Is(err, app.ErrEditorUnsupported) {
		t.Fatalf("错误 = %v，期望 ErrEditorUnsupported", err)
	}
}

// TestPrepareEditorProjectValidation 缺少参数时同步失败，不触碰文件系统。
func TestPrepareEditorProjectValidation(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	if _, err := svc.PrepareEditorProject(EditorProjectOptions{Folder: t.TempDir()}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("缺少组件名：%v", err)
	}
	if _, err := svc.PrepareEditorProject(EditorProjectOptions{Key: "mingw"}); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("缺少文件夹：%v", err)
	}
}

// TestHistoryAndDiagnostics 安装会写入人话记录与结构化诊断日志。
func TestHistoryAndDiagnostics(t *testing.T) {
	svc, _, events := newTestService(t, fakeInstallOK)
	if _, err := svc.StartInstall(InstallOptions{Key: "mingw"}); err != nil {
		t.Fatalf("StartInstall 失败：%v", err)
	}
	if ev := waitEvent(t, events); ev.name != EventDone {
		t.Fatalf("事件 = %q，期望 %q", ev.name, EventDone)
	}

	entries, err := svc.History()
	if err != nil {
		t.Fatalf("History 失败：%v", err)
	}
	if len(entries) < 2 {
		t.Fatalf("操作记录不足：%+v", entries)
	}
	joined := entries[0].Text + entries[1].Text
	if !strings.Contains(joined, "开始安装") || !strings.Contains(joined, "已安装") {
		t.Fatalf("操作记录不完整：%+v", entries)
	}

	diag, err := svc.Diagnostics()
	if err != nil {
		t.Fatalf("Diagnostics 失败：%v", err)
	}
	for _, want := range []string{"EnvReady 诊断信息", "install.start", "install.done"} {
		if !strings.Contains(diag, want) {
			t.Errorf("诊断信息缺少 %q：\n%s", want, diag)
		}
	}
}

// TestSettingsSaveAndReload 设置持久化、校验与新服务加载。
func TestSettingsSaveAndReload(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	view := svc.Settings()
	if view.ProxyURL != "" || view.EnvRoot != svc.core.cfg.EnvRoot {
		t.Fatalf("初始设置不符：%+v", view)
	}

	for _, bad := range []string{"ftp://127.0.0.1:8080", "http://", "http:///path"} {
		if _, err := svc.SaveSettings(SettingsOptions{ProxyURL: bad}); !errors.Is(err, ErrInvalidOptions) {
			t.Errorf("代理 %q 应被拒绝，得到 %v", bad, err)
		}
	}

	saved, err := svc.SaveSettings(SettingsOptions{ProxyURL: " http://127.0.0.1:8080 "})
	if err != nil {
		t.Fatalf("SaveSettings 失败：%v", err)
	}
	if saved.ProxyURL != "http://127.0.0.1:8080" {
		t.Fatalf("保存后的代理 = %q", saved.ProxyURL)
	}
	raw, err := os.ReadFile(svc.core.cfg.SettingsPath)
	if err != nil {
		t.Fatalf("读取设置文件失败：%v", err)
	}
	if !strings.Contains(string(raw), "127.0.0.1:8080") {
		t.Fatalf("设置文件内容不符：%s", raw)
	}

	svc2, _, err := NewService(Config{
		EnvRoot:      t.TempDir(),
		Downloads:    t.TempDir(),
		BackupDir:    t.TempDir(),
		LogsDir:      t.TempDir(),
		SettingsPath: svc.core.cfg.SettingsPath,
		PathValue:    t.TempDir(),
	})
	if err != nil {
		t.Fatalf("重新加载服务失败：%v", err)
	}
	if got := svc2.Settings().ProxyURL; got != "http://127.0.0.1:8080" {
		t.Fatalf("重新加载的代理 = %q", got)
	}

	cleared, err := svc2.SaveSettings(SettingsOptions{})
	if err != nil || cleared.ProxyURL != "" {
		t.Fatalf("清除代理失败：%+v, %v", cleared, err)
	}
}

// TestBackupsListAndValidation 备份列表只读，拒绝路径穿越。
func TestBackupsListAndValidation(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	backupDir := svc.core.cfg.BackupDir
	payload := `{"component":"mingw","created_at":"2026-12-11T10:00:00Z"}`
	if err := os.WriteFile(filepath.Join(backupDir, "env-mingw-20261211-100000.json"), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(backupDir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	items, err := svc.Backups()
	if err != nil {
		t.Fatalf("Backups 失败：%v", err)
	}
	if len(items) != 1 || items[0].Component != "mingw" || items[0].CreatedAt == "" {
		t.Fatalf("备份列表不符：%+v", items)
	}

	for _, name := range []string{"../secret.json", "sub/file.json", "missing.json", "notes.txt"} {
		if err := svc.RestoreBackup(name); err == nil {
			t.Errorf("RestoreBackup(%q) 应失败", name)
		}
	}
}

// TestVersionsAndRemove 只允许删除非当前、带安装记录的版本。
func TestVersionsAndRemove(t *testing.T) {
	envRoot := t.TempDir()
	makeVersion := func(version string, record bool) string {
		dir := filepath.Join(envRoot, "mingw", version)
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bin", "gcc.exe"), []byte("gcc"), 0o644); err != nil {
			t.Fatal(err)
		}
		if record {
			if err := install.WriteRecord(dir, install.Record{
				Key:         "mingw",
				Version:     version,
				Verified:    true,
				InstalledAt: time.Now(),
			}); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	activeDir := makeVersion("1.0.0", true)
	oldDir := makeVersion("0.9.0", true)
	noRecord := makeVersion("0.8.0", false)
	if err := os.WriteFile(filepath.Join(envRoot, ".active.json"), []byte(`{"mingw":"1.0.0"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	svc, _, _ := newTestServiceWithRoot(t, envRoot, fakeInstallOK)
	items, err := svc.Versions()
	if err != nil {
		t.Fatalf("Versions 失败：%v", err)
	}
	if len(items) != 3 {
		t.Fatalf("版本数 = %d，期望 3：%+v", len(items), items)
	}
	for _, item := range items {
		if item.Version == "1.0.0" && (!item.Active || !item.Verified || item.SizeBytes <= 0) {
			t.Errorf("激活版本字段不符：%+v", item)
		}
	}

	if err := svc.RemoveVersion("mingw", "1.0.0"); err == nil {
		t.Error("删除当前版本应失败")
	}
	if err := svc.RemoveVersion("mingw", "0.8.0"); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("无安装记录的版本应拒绝，得到 %v", err)
	}
	if err := svc.RemoveVersion("mingw", "../1.0.0"); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("路径穿越应拒绝，得到 %v", err)
	}
	if err := svc.RemoveVersion("mingw", "0.9.0"); err != nil {
		t.Fatalf("删除旧版本失败：%v", err)
	}
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Errorf("旧版本目录未被删除：%v", err)
	}
	if _, err := os.Stat(activeDir); err != nil {
		t.Errorf("当前版本目录不应被删除：%v", err)
	}
	if _, err := os.Stat(noRecord); err != nil {
		t.Errorf("无记录目录不应被删除：%v", err)
	}
}

// TestVerifyInstall 重新验证走注入实现，并写入操作记录。
func TestVerifyInstall(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	svc.core.verify = func(_ context.Context, req app.VerifyRequest) (app.VerifyResult, error) {
		return app.VerifyResult{
			Key:           req.Key,
			Version:       "16.2.0",
			Dir:           `C:\envs\mingw\16.2.0`,
			VerifyVersion: "16.2.0",
			Output:        "gcc (GCC) 16.2.0",
			SmokeChecked:  true,
		}, nil
	}

	res, err := svc.VerifyInstall("mingw", "")
	if err != nil {
		t.Fatalf("VerifyInstall 失败：%v", err)
	}
	if res.Version != "16.2.0" || !res.SmokeChecked || res.Output == "" {
		t.Fatalf("结果不符：%+v", res)
	}
	entries, err := svc.History()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 || !strings.Contains(entries[len(entries)-1].Text, "重新验证") {
		t.Fatalf("操作记录不符：%+v", entries)
	}

	if _, err := svc.VerifyInstall("  ", ""); !errors.Is(err, ErrInvalidOptions) {
		t.Errorf("缺少组件名应失败，得到 %v", err)
	}

	svc.core.verify = func(context.Context, app.VerifyRequest) (app.VerifyResult, error) {
		return app.VerifyResult{}, errors.New("自检失败")
	}
	if _, err := svc.VerifyInstall("mingw", ""); err == nil {
		t.Fatal("验证失败应返回错误")
	}
}

// TestLogEnvChange 环境变量内部日志记录备份、广播与回读结果，不写真实注册表。
func TestLogEnvChange(t *testing.T) {
	svc, _, _ := newTestService(t, fakeInstallOK)
	svc.core.logEnvChange(TaskInfo{Key: "mingw", Version: "16.2.0"}, app.EnvChange{
		Component:   "mingw",
		OldPath:     `C:\a;C:\b`,
		NewPath:     `C:\a;C:\b;C:\envs\mingw\16.2.0\bin`,
		BackupFile:  `C:\backup\env-mingw.json`,
		Broadcasted: true,
		ReadBackOK:  true,
	}, nil)

	diag, err := svc.Diagnostics()
	if err != nil {
		t.Fatalf("Diagnostics 失败：%v", err)
	}
	for _, want := range []string{`"module":"envvar"`, "broadcast=true", "readback=true", "env-mingw.json", `"result":"applied"`} {
		if !strings.Contains(diag, want) {
			t.Errorf("环境变量日志缺少 %q：\n%s", want, diag)
		}
	}

	svc.core.logEnvChange(TaskInfo{Key: "mingw", Version: "16.2.0"}, app.EnvChange{Component: "mingw"}, errors.New("写入失败"))
	diag, err = svc.Diagnostics()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diag, `"result":"failed"`) || !strings.Contains(diag, "写入失败") {
		t.Errorf("失败日志不符：\n%s", diag)
	}
}

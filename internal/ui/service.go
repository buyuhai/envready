// 本文件负责：实现界面与内核之间的绑定服务：启动安装、上报进度、取消与结果事件。
// 边界：不做下载/解压/环境变量规则（都在 app 与更下层）；不直接依赖 Wails 运行时
// （事件发射器由 internal/gui 注入，因此本包可以在没有图形库的环境里测试）。
//
// 安全约束：前端只能选择"装哪个组件、哪个版本、是否覆盖"，不能指定清单地址或任何路径；
// 这些值由桌面壳通过 Config 注入。否则一个被篡改的前端页面就能把下载指向任意地址。

package ui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/buyuhai/envready/internal/app"
	"github.com/buyuhai/envready/internal/buildinfo"
)

// 事件名。前端通过 window.runtime.EventsOn 订阅；改动等于改协议，必须同步前端。
const (
	// EventProgress 是下载进度事件。
	EventProgress = "envready:install:progress"
	// EventDone 是安装成功事件。
	EventDone = "envready:install:done"
	// EventFailed 是安装失败事件。
	EventFailed = "envready:install:failed"
	// EventCancelled 是用户取消事件（不是错误）。
	EventCancelled = "envready:install:cancelled"
)

var (
	// ErrInvalidOptions 表示前端提交的参数不合法。
	ErrInvalidOptions = errors.New("安装参数不合法")
	// ErrBusy 表示已有安装任务在进行（同一时刻只允许一个，避免并发改环境变量）。
	ErrBusy = errors.New("已有安装任务正在进行")
	// ErrNotReady 表示界面事件通道尚未就绪（通常说明 OnStartup 还没执行）。
	ErrNotReady = errors.New("界面事件通道尚未就绪")
	// ErrNotConfigured 表示组件清单尚未配置，无法开始安装。
	ErrNotConfigured = errors.New("组件清单尚未配置")
)

// Config 是桌面壳注入的安装配置，前端不能修改。
type Config struct {
	// ManifestSource 是组件清单：本地路径或 https 地址。
	ManifestSource string
	// EnvRoot 是环境根目录（用户资产）。
	EnvRoot string
	// Downloads 是安装包缓存目录。
	Downloads string
	// BackupDir 是环境变量备份目录。
	BackupDir string
}

// InstallOptions 是前端唯一能提交的安装参数。
type InstallOptions struct {
	// Key 是组件标识，例如 "python"。
	Key string `json:"key"`
	// Version 为空时使用清单里的推荐版本。
	Version string `json:"version"`
	// Force 为 true 时允许覆盖已存在的同版本。
	Force bool `json:"force"`
}

// TaskInfo 描述一个已启动的安装任务。
type TaskInfo struct {
	ID      string `json:"id"`
	Key     string `json:"key"`
	Version string `json:"version"`
}

// TaskState 是当前任务状态，供界面刷新后恢复显示。
type TaskState struct {
	Active  bool   `json:"active"`
	ID      string `json:"id"`
	Key     string `json:"key"`
	Version string `json:"version"`
}

// Progress 是发给前端的下载进度。
type Progress struct {
	TaskID       string `json:"taskId"`
	Key          string `json:"key"`
	Downloaded   int64  `json:"downloaded"`
	Total        int64  `json:"total"`
	UnknownTotal bool   `json:"unknownTotal"`
}

// InstallResult 是安装完成后的结果（前端展示所需的最小集合）。
type InstallResult struct {
	Key           string   `json:"key"`
	Version       string   `json:"version"`
	Dir           string   `json:"dir"`
	Verified      bool     `json:"verified"`
	VerifyVersion string   `json:"verifyVersion"`
	EnvChanged    bool     `json:"envChanged"`
	BackupFile    string   `json:"backupFile"`
	PostNotes     []string `json:"postNotes"`
}

// Done 是安装成功事件的载荷。
type Done struct {
	TaskID string        `json:"taskId"`
	Result InstallResult `json:"result"`
}

// Failure 是安装失败事件的载荷。
//
// Message 目前直接使用错误文本；i18n 落地后应改为"错误分类 + 人话模板"。
type Failure struct {
	TaskID  string `json:"taskId"`
	Key     string `json:"key"`
	Message string `json:"message"`
}

// Cancelled 是取消事件的载荷。
type Cancelled struct {
	TaskID string `json:"taskId"`
	Key    string `json:"key"`
}

// installFunc 是安装操作的抽象，测试可注入假实现。
type installFunc func(context.Context, app.InstallRequest) (app.InstallResult, error)

// Service 是唯一交给 Wails Bind 的对象；它的导出方法都会成为前端 API。
type Service struct {
	core *core
}

// Controller 持有不暴露给前端的能力：注入事件发射器、关停任务。
// 它不会被传给 Wails 的 Bind，因此 AttachEmitter/Shutdown 不会成为前端 API。
type Controller struct {
	core *core
}

// core 是 Service 与 Controller 共享的状态。
type core struct {
	cfg     Config
	install installFunc

	mu     sync.Mutex
	emit   func(name string, data ...interface{})
	active *activeTask
}

// activeTask 是一次进行中的安装。
type activeTask struct {
	info   TaskInfo
	cancel context.CancelFunc
}

// NewService 创建一个绑定服务与一个仅给桌面壳使用的控制器。
//
// 失败：EnvRoot / Downloads / BackupDir 为空（说明桌面壳装配不完整）。
// 副作用：无；不会创建目录或开始任何任务。
func NewService(cfg Config) (*Service, *Controller, error) {
	cfg.ManifestSource = strings.TrimSpace(cfg.ManifestSource)
	cfg.EnvRoot = strings.TrimSpace(cfg.EnvRoot)
	cfg.Downloads = strings.TrimSpace(cfg.Downloads)
	cfg.BackupDir = strings.TrimSpace(cfg.BackupDir)

	switch {
	case cfg.EnvRoot == "":
		return nil, nil, fmt.Errorf("%w: 缺少环境根目录", ErrInvalidOptions)
	case cfg.Downloads == "":
		return nil, nil, fmt.Errorf("%w: 缺少下载目录", ErrInvalidOptions)
	case cfg.BackupDir == "":
		return nil, nil, fmt.Errorf("%w: 缺少备份目录", ErrInvalidOptions)
	}

	c := &core{cfg: cfg, install: app.Install}
	return &Service{core: c}, &Controller{core: c}, nil
}

// Version 返回程序版本号（构建时注入；未注入时为 dev）。
func (s *Service) Version() string {
	return buildinfo.Version
}

// StartInstall 启动一次安装并立即返回任务信息；结果通过事件上报。
//
// 失败：缺少组件名、清单未配置、事件通道未就绪、已有任务在进行、任务编号生成失败。
// 副作用：启动一个后台 goroutine，可能下载安装包并修改环境变量（由 app 负责）。
func (s *Service) StartInstall(opts InstallOptions) (TaskInfo, error) {
	key := strings.TrimSpace(opts.Key)
	if key == "" {
		return TaskInfo{}, fmt.Errorf("%w: 缺少组件名", ErrInvalidOptions)
	}
	if s.core.cfg.ManifestSource == "" {
		return TaskInfo{}, ErrNotConfigured
	}

	c := s.core
	c.mu.Lock()
	if c.emit == nil {
		c.mu.Unlock()
		return TaskInfo{}, ErrNotReady
	}
	if c.active != nil {
		busyKey := c.active.info.Key
		c.mu.Unlock()
		return TaskInfo{}, fmt.Errorf("%w: %s", ErrBusy, busyKey)
	}

	id, err := newTaskID()
	if err != nil {
		c.mu.Unlock()
		return TaskInfo{}, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	info := TaskInfo{ID: id, Key: key, Version: strings.TrimSpace(opts.Version)}
	c.active = &activeTask{info: info, cancel: cancel}
	c.mu.Unlock()

	go c.runInstall(ctx, cancel, info, opts)
	return info, nil
}

// CancelInstall 取消指定的任务。
//
// 失败：缺少任务编号、编号与当前任务不匹配。
// 已经结束的任务视为无需取消（幂等），返回 nil。
// 副作用：取消后台安装的 context；下载会在数据块边界停止。
func (s *Service) CancelInstall(taskID string) error {
	id := strings.TrimSpace(taskID)
	if id == "" {
		return fmt.Errorf("%w: 缺少任务编号", ErrInvalidOptions)
	}

	c := s.core
	c.mu.Lock()
	if c.active == nil {
		c.mu.Unlock()
		return nil
	}
	if c.active.info.ID != id {
		activeID := c.active.info.ID
		c.mu.Unlock()
		return fmt.Errorf("任务编号不匹配：当前任务 %s，请求取消 %s", activeID, id)
	}
	cancel := c.active.cancel
	c.mu.Unlock()

	cancel()
	return nil
}

// CurrentTask 返回当前正在进行的任务；没有任务时 Active 为 false。
func (s *Service) CurrentTask() TaskState {
	c := s.core
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.active == nil {
		return TaskState{}
	}
	return TaskState{
		Active:  true,
		ID:      c.active.info.ID,
		Key:     c.active.info.Key,
		Version: c.active.info.Version,
	}
}

// AttachEmitter 注入事件发射器；只应由 internal/gui 在 Wails OnStartup 中调用。
//
// 参数 emit 不能为 nil；为 nil 时忽略，避免把服务置于"永远无法上报"的状态。
func (c *Controller) AttachEmitter(emit func(name string, data ...interface{})) {
	if emit == nil {
		return
	}
	c.core.mu.Lock()
	c.core.emit = emit
	c.core.mu.Unlock()
}

// Shutdown 取消正在进行的安装；程序退出前由 internal/gui 调用。
// 不会等待后台 goroutine 结束（Wails 正在关闭，界面已经不在）。
func (c *Controller) Shutdown() {
	c.core.mu.Lock()
	var cancel context.CancelFunc
	if c.core.active != nil {
		cancel = c.core.active.cancel
	}
	c.core.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

// runInstall 执行一次安装并把结果转成事件。
//
// 失败：错误通过 EventFailed 上报；上下文取消通过 EventCancelled 上报。
// 副作用：调用 app.Install（下载、解压、写环境变量）。
func (c *core) runInstall(ctx context.Context, cancel context.CancelFunc, info TaskInfo, opts InstallOptions) {
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			c.finish(info.ID)
			c.emitEvent(EventFailed, Failure{
				TaskID:  info.ID,
				Key:     info.Key,
				Message: fmt.Sprintf("安装过程中发生内部错误：%v", r),
			})
		}
	}()

	req := app.InstallRequest{
		Key:            info.Key,
		Version:        info.Version,
		ManifestSource: c.cfg.ManifestSource,
		EnvRoot:        c.cfg.EnvRoot,
		Downloads:      c.cfg.Downloads,
		BackupDir:      c.cfg.BackupDir,
		Force:          opts.Force,
		Progress: func(p app.Progress) {
			if ctx.Err() != nil {
				return
			}
			c.emitEvent(EventProgress, Progress{
				TaskID:       info.ID,
				Key:          info.Key,
				Downloaded:   p.Downloaded,
				Total:        p.Total,
				UnknownTotal: p.UnknownTotal,
			})
		},
	}

	res, err := c.install(ctx, req)
	if err != nil {
		c.finish(info.ID)
		if errors.Is(err, context.Canceled) {
			c.emitEvent(EventCancelled, Cancelled{TaskID: info.ID, Key: info.Key})
			return
		}
		c.emitEvent(EventFailed, Failure{
			TaskID:  info.ID,
			Key:     info.Key,
			Message: err.Error(),
		})
		return
	}

	c.finish(info.ID)
	c.emitEvent(EventDone, Done{
		TaskID: info.ID,
		Result: InstallResult{
			Key:           res.Component,
			Version:       res.Version,
			Dir:           res.Dir,
			Verified:      res.Verified,
			VerifyVersion: res.VerifyVersion,
			EnvChanged:    res.EnvChanged,
			BackupFile:    res.BackupFile,
			PostNotes:     res.PostNotes,
		},
	})
}

// finish 在任务仍是当前任务时清空 active，避免误清新任务的记录。
func (c *core) finish(id string) {
	c.mu.Lock()
	if c.active != nil && c.active.info.ID == id {
		c.active = nil
	}
	c.mu.Unlock()
}

// emitEvent 在不持有锁的情况下调用发射器，避免与回调互相等待。
func (c *core) emitEvent(name string, data interface{}) {
	c.mu.Lock()
	emit := c.emit
	c.mu.Unlock()
	if emit != nil {
		emit(name, data)
	}
}

// newTaskID 生成一个短随机任务编号，供前端识别事件是否属于自己发起的任务。
func newTaskID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("生成任务编号失败：%w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

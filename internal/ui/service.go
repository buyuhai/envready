// 本文件负责：实现界面与内核之间的绑定服务：组件目录、启动安装、进度、取消与结果事件。
// 边界：不做下载/解压/环境变量规则（都在 app 与更下层）；不直接依赖 Wails 运行时
// （事件发射器由 internal/gui 注入，因此本包可以在没有图形库的环境里测试）。
//
// 安全约束：前端只能选择"装哪个组件、哪个版本、是否覆盖"，不能指定清单地址或任何路径；
// 目录来源由桌面壳通过 Config 注入。否则一个被篡改的前端页面就能把下载指向任意地址。

package ui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/buyuhai/envready/internal/app"
	"github.com/buyuhai/envready/internal/buildinfo"
	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/logging"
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
	// EventPhase 是安装阶段事件（准备 / 下载 / 解压 / 检查 / 设置）。
	EventPhase = "envready:install:phase"
)

var (
	// ErrInvalidOptions 表示前端提交的参数不合法。
	ErrInvalidOptions = errors.New("安装参数不合法")
	// ErrBusy 表示已有安装任务在进行（同一时刻只允许一个，避免并发改环境变量）。
	ErrBusy = errors.New("已有安装任务正在进行")
	// ErrNotReady 表示界面事件通道尚未就绪（通常说明 OnStartup 还没执行）。
	ErrNotReady = errors.New("界面事件通道尚未就绪")
)

// Config 是桌面壳注入的配置，前端不能修改。
type Config struct {
	// IndexSource 是组件索引：本地路径或 https 地址；为空时使用内置示例清单。
	IndexSource string
	// EnvRoot 是环境根目录（用户资产）。
	EnvRoot string
	// Downloads 是安装包缓存目录。
	Downloads string
	// BackupDir 是环境变量备份目录。
	BackupDir string
	// LogsDir 是操作记录与诊断日志目录。
	LogsDir string
	// SettingsPath 是设置文件路径（通常为 <APP_ROOT>/settings.json）。
	SettingsPath string
	// PathValue 通常留空（读取用户 PATH）；测试或诊断可注入。
	PathValue string
}

// CatalogSource 描述当前组件目录的来源；界面必须把它显示出来。
type CatalogSource struct {
	Kind        string `json:"kind"`
	Description string `json:"description"`
	UpdatedAt   string `json:"updatedAt"`
	IsExample   bool   `json:"isExample"`
	Note        string `json:"note"`
}

// Category 是组件分类。
type Category struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Order int    `json:"order"`
	Intro string `json:"intro"`
}

// CatalogView 是组件列表的完整返回。
type CatalogView struct {
	Source     CatalogSource   `json:"source"`
	Categories []Category      `json:"categories"`
	Components []ComponentCard `json:"components"`
}

// ComponentCard 是组件列表里的一个卡片（不含版本细节）。
type ComponentCard struct {
	Key               string   `json:"key"`
	Name              string   `json:"name"`
	Category          string   `json:"category"`
	Summary           string   `json:"summary"`
	Aliases           []string `json:"aliases"`
	Supported         bool     `json:"supported"`
	Status            string   `json:"status"`
	StatusNote        string   `json:"statusNote"`
	ActiveVersion     string   `json:"activeVersion"`
	InstalledVersions int      `json:"installedVersions"`
}

// ComponentStatus 是组件在当前机器上的状态摘要。
type ComponentStatus struct {
	State         string          `json:"state"`
	ActiveVersion string          `json:"activeVersion"`
	ActiveDir     string          `json:"activeDir"`
	ExternalPath  string          `json:"externalPath"`
	Notes         []string        `json:"notes"`
	Versions      []VersionStatus `json:"versions"`
}

// VersionStatus 是单个已安装版本的状态。
type VersionStatus struct {
	Version  string `json:"version"`
	Dir      string `json:"dir"`
	State    string `json:"state"`
	Verified bool   `json:"verified"`
	Active   bool   `json:"active"`
}

// ComponentDetail 是单个组件的详情（版本、体积、说明）。
type ComponentDetail struct {
	Key                   string          `json:"key"`
	Name                  string          `json:"name"`
	Category              string          `json:"category"`
	Summary               string          `json:"summary"`
	NotesForUser          string          `json:"notesForUser"`
	License               string          `json:"license"`
	OfficialPage          string          `json:"officialPage"`
	RequiresSpaceFreePath bool            `json:"requiresSpaceFreePath"`
	Versions              []VersionCard   `json:"versions"`
	Status                ComponentStatus `json:"status"`
}

// VersionCard 是一个版本的展示信息（只针对当前平台）。
type VersionCard struct {
	Version       string   `json:"version"`
	Label         string   `json:"label"`
	ReleasedAt    string   `json:"releasedAt"`
	Recommended   bool     `json:"recommended"`
	Supported     bool     `json:"supported"`
	SizeBytes     int64    `json:"sizeBytes"`
	InstallKind   string   `json:"installKind"`
	PostNotes     []string `json:"postNotes"`
	VerifyCommand string   `json:"verifyCommand"`
	VerifyArgs    []string `json:"verifyArgs"`
}

// EditorProjectOptions 是前端提交的编辑器配置生成参数。
type EditorProjectOptions struct {
	// Key 是组件标识，目前只支持 "mingw"。
	Key string `json:"key"`
	// Version 为空时使用当前激活版本。
	Version string `json:"version"`
	// Folder 是用户通过原生文件夹选择器选中的绝对路径。
	Folder string `json:"folder"`
	// CreateExample 为 true 时创建练习项目；为 false 时只写 .vscode 配置。
	CreateExample bool `json:"createExample"`
}

// VerifyResult 是重新验证的结果。
type VerifyResult struct {
	Key           string `json:"key"`
	Version       string `json:"version"`
	Dir           string `json:"dir"`
	VerifyVersion string `json:"verifyVersion"`
	Output        string `json:"output"`
	SmokeChecked  bool   `json:"smokeChecked"`
}

// EditorProject 是编辑器配置的生成结果。
type EditorProject struct {
	Folder   string   `json:"folder"`
	Version  string   `json:"version"`
	GccPath  string   `json:"gccPath"`
	Files    []string `json:"files"`
	Backups  []string `json:"backups"`
	Warnings []string `json:"warnings"`
	Example  bool     `json:"example"`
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
	VerifyOutput  string   `json:"verifyOutput"`
	EnvChanged    bool     `json:"envChanged"`
	BackupFile    string   `json:"backupFile"`
	PostNotes     []string `json:"postNotes"`
}

// Done 是安装成功事件的载荷。
type Done struct {
	TaskID string        `json:"taskId"`
	Key    string        `json:"key"`
	Result InstallResult `json:"result"`
}

// Failure 是安装失败事件的载荷。
//
// Message 目前直接使用错误文本；i18n 落地后应改为"错误分类 + 人话模板"。
type Failure struct {
	TaskID  string `json:"taskId"`
	Key     string `json:"key"`
	Phase   string `json:"phase"`
	Message string `json:"message"`
}

// Cancelled 是取消事件的载荷。
type Cancelled struct {
	TaskID string `json:"taskId"`
	Key    string `json:"key"`
	Phase  string `json:"phase"`
}

// PhaseEvent 是安装阶段事件的载荷。
type PhaseEvent struct {
	TaskID string `json:"taskId"`
	Key    string `json:"key"`
	Phase  string `json:"phase"`
}

// Environment 是界面需要展示的环境信息。
type Environment struct {
	EnvRoot string `json:"envRoot"`
}

// HistoryEntry 是「我做过什么」里的一条记录。
type HistoryEntry struct {
	At   string `json:"at"`
	Text string `json:"text"`
}

// installFunc 是安装操作的抽象，测试可注入假实现。
type installFunc func(context.Context, app.InstallRequest, []byte) (app.InstallResult, error)

// verifyFunc 是重新验证的抽象，测试可注入假实现。
type verifyFunc func(context.Context, app.VerifyRequest) (app.VerifyResult, error)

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
	verify  verifyFunc
	log     *logging.Logger

	settingsMu sync.RWMutex
	settings   settingsFile
	httpc      *http.Client

	mu     sync.Mutex
	emit   func(name string, data ...interface{})
	active *activeTask

	// catalogMu 保护目录与组件清单缓存；它独立于任务锁，
	// 避免网络请求期间阻塞进度/取消操作。
	catalogMu  sync.Mutex
	catalog    *app.Catalog
	components map[string]cachedComponent
}

// activeTask 是一次进行中的安装。
type activeTask struct {
	info   TaskInfo
	cancel context.CancelFunc
}

// cachedComponent 是已加载的组件清单（原始字节 + 解析结果）。
type cachedComponent struct {
	raw    []byte
	parsed *component.Component
}

// NewService 创建一个绑定服务与一个仅给桌面壳使用的控制器。
//
// 失败：EnvRoot / Downloads / BackupDir 为空（说明桌面壳装配不完整）。
// 副作用：无；不会创建目录或开始任何任务。
func NewService(cfg Config) (*Service, *Controller, error) {
	cfg.IndexSource = strings.TrimSpace(cfg.IndexSource)
	cfg.EnvRoot = strings.TrimSpace(cfg.EnvRoot)
	cfg.Downloads = strings.TrimSpace(cfg.Downloads)
	cfg.BackupDir = strings.TrimSpace(cfg.BackupDir)
	cfg.LogsDir = strings.TrimSpace(cfg.LogsDir)
	cfg.SettingsPath = strings.TrimSpace(cfg.SettingsPath)
	cfg.PathValue = strings.TrimSpace(cfg.PathValue)

	switch {
	case cfg.EnvRoot == "":
		return nil, nil, fmt.Errorf("%w: 缺少环境根目录", ErrInvalidOptions)
	case cfg.Downloads == "":
		return nil, nil, fmt.Errorf("%w: 缺少下载目录", ErrInvalidOptions)
	case cfg.BackupDir == "":
		return nil, nil, fmt.Errorf("%w: 缺少备份目录", ErrInvalidOptions)
	case cfg.LogsDir == "":
		return nil, nil, fmt.Errorf("%w: 缺少日志目录", ErrInvalidOptions)
	case cfg.SettingsPath == "":
		return nil, nil, fmt.Errorf("%w: 缺少设置文件路径", ErrInvalidOptions)
	}

	logger, err := logging.New(logging.Options{Dir: cfg.LogsDir})
	if err != nil {
		return nil, nil, fmt.Errorf("初始化日志失败：%w", err)
	}

	settings, settingsErr := loadSettings(cfg.SettingsPath)
	if settingsErr != nil {
		_ = logger.History("读取设置失败，已使用默认设置：" + settingsErr.Error())
		settings = settingsFile{}
	}
	client, clientErr := newHTTPClient(settings.ProxyURL)
	if clientErr != nil {
		_ = logger.History("代理设置不可用，已忽略：" + clientErr.Error())
		settings.ProxyURL = ""
		client, _ = newHTTPClient("")
	}

	c := &core{
		cfg:        cfg,
		install:    app.InstallFromManifest,
		verify:     app.VerifyInstalled,
		log:        logger,
		settings:   settings,
		httpc:      client,
		components: make(map[string]cachedComponent),
	}
	return &Service{core: c}, &Controller{core: c}, nil
}

// Version 返回程序版本号（构建时注入；未注入时为 dev）。
func (s *Service) Version() string {
	return buildinfo.Version
}

// Environment 返回环境根目录，供确认页展示"装在哪"。
func (s *Service) Environment() Environment {
	return Environment{EnvRoot: s.core.cfg.EnvRoot}
}

// History 返回最近的操作记录（人话版），供「我做过什么」页面展示。
//
// 失败：日志读取失败。没有记录时返回空列表。
func (s *Service) History() ([]HistoryEntry, error) {
	entries, err := s.core.log.HistoryEntries(200)
	if err != nil {
		return nil, err
	}
	out := make([]HistoryEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, HistoryEntry{At: e.At, Text: e.Text})
	}
	return out, nil
}

// Diagnostics 返回可复制的诊断信息（环境概要 + 最近诊断日志）。
//
// 失败：日志读取失败。返回值已经在写入时脱敏。
func (s *Service) Diagnostics() (string, error) {
	c := s.core
	lines, err := c.log.Tail(200)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("EnvReady 诊断信息\n")
	fmt.Fprintf(&b, "版本：%s\n", buildinfo.Version)
	fmt.Fprintf(&b, "系统：%s/%s\n", runtime.GOOS, runtime.GOARCH)
	fmt.Fprintf(&b, "环境根：%s\n", c.log.Redact(c.cfg.EnvRoot))
	fmt.Fprintf(&b, "日志目录：%s\n", c.log.Redact(c.cfg.LogsDir))
	fmt.Fprintf(&b, "生成时间：%s\n", time.Now().Format(time.RFC3339))
	b.WriteString("\n最近诊断日志：\n")
	if len(lines) == 0 {
		b.WriteString("（暂无）\n")
	}
	for _, line := range lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// ListComponents 返回组件目录（索引里的分类、卡片与当前状态）。
//
// 失败：目录来源读取/解析失败。
// 副作用：首次调用可能发起 HTTPS 请求；会读取环境根与用户 PATH。结果会被缓存。
//
// 说明：S3 的组件数量很少，列表直接做完整检测以保证状态准确；
// 组件数量增长后可拆成"列表基础检测 + 详情完整检测"。
func (s *Service) ListComponents() (CatalogView, error) {
	c := s.core
	c.catalogMu.Lock()
	cat, err := c.catalogLocked(context.Background())
	if err != nil {
		c.catalogMu.Unlock()
		return CatalogView{}, fmt.Errorf("读取组件目录失败：%w", err)
	}

	view := CatalogView{
		Source: CatalogSource{
			Kind:        string(cat.Source.Kind),
			Description: cat.Source.Description,
			UpdatedAt:   cat.Source.UpdatedAt,
			IsExample:   cat.Source.IsExample,
			Note:        cat.Source.Note,
		},
		Categories: make([]Category, 0, len(cat.Index.Categories)),
		Components: make([]ComponentCard, 0, len(cat.Index.Components)),
	}
	for _, category := range cat.Index.Categories {
		view.Categories = append(view.Categories, Category{
			Key:   category.Key,
			Name:  category.Name,
			Order: category.Order,
			Intro: category.Intro,
		})
	}

	type pending struct {
		key     string
		comp    *component.Component
		loadErr error
		index   int
	}
	pendingList := make([]pending, 0, len(cat.Index.Components))
	for _, entry := range cat.Index.Components {
		idx := len(view.Components)
		view.Components = append(view.Components, ComponentCard{
			Key:       entry.Key,
			Name:      entry.Name,
			Category:  entry.Category,
			Summary:   entry.Summary,
			Aliases:   entry.Aliases,
			Supported: entry.Supported,
		})
		if !entry.Supported {
			// 不可用状态由卡片的 Supported 字段表达，前端显示"暂不可用"。
			view.Components[idx].Status = string(app.StateNotInstalled)
			continue
		}
		_, parsed, cerr := c.componentLocked(context.Background(), cat, entry.Key)
		pendingList = append(pendingList, pending{
			key: entry.Key, comp: parsed, loadErr: cerr, index: idx,
		})
	}
	c.catalogMu.Unlock()

	for _, p := range pendingList {
		if p.loadErr != nil {
			view.Components[p.index].Status = string(app.StateBroken)
			view.Components[p.index].StatusNote = p.loadErr.Error()
			continue
		}
		st, derr := app.Detect(context.Background(), app.DetectRequest{
			Key:       p.key,
			EnvRoot:   c.cfg.EnvRoot,
			Component: p.comp,
			PathValue: c.cfg.PathValue,
		})
		if derr != nil {
			view.Components[p.index].Status = string(app.StateBroken)
			view.Components[p.index].StatusNote = derr.Error()
			continue
		}
		view.Components[p.index].Status = string(st.State)
		view.Components[p.index].ActiveVersion = st.ActiveVersion
		view.Components[p.index].InstalledVersions = len(st.Versions)
	}
	return view, nil
}

// GetComponent 返回单个组件的详情（版本、体积、说明与当前状态）。
//
// 失败：组件名缺失、组件不存在/不可用、清单读取或校验失败。
// 副作用：首次读取某组件时可能发起 HTTPS 请求；会读取环境根与用户 PATH。
func (s *Service) GetComponent(key string) (ComponentDetail, error) {
	k := strings.TrimSpace(key)
	if k == "" {
		return ComponentDetail{}, fmt.Errorf("%w: 缺少组件名", ErrInvalidOptions)
	}

	c := s.core
	c.catalogMu.Lock()
	cat, err := c.catalogLocked(context.Background())
	if err != nil {
		c.catalogMu.Unlock()
		return ComponentDetail{}, fmt.Errorf("读取组件目录失败：%w", err)
	}
	entry, ok := cat.Index.Find(k)
	if !ok {
		c.catalogMu.Unlock()
		return ComponentDetail{}, fmt.Errorf("%w: %s", app.ErrComponentNotFound, k)
	}
	if !entry.Supported {
		c.catalogMu.Unlock()
		return ComponentDetail{}, fmt.Errorf("%w: %s", app.ErrComponentUnsupported, k)
	}
	_, parsed, err := c.componentLocked(context.Background(), cat, k)
	c.catalogMu.Unlock()
	if err != nil {
		return ComponentDetail{}, err
	}

	detail := ComponentDetail{
		Key:                   parsed.Key,
		Name:                  parsed.Name,
		Category:              entry.Category,
		Summary:               entry.Summary,
		NotesForUser:          parsed.NotesForUser,
		License:               parsed.License,
		OfficialPage:          parsed.Official.Page,
		RequiresSpaceFreePath: parsed.Requirements.SpaceFreePath,
		Versions:              make([]VersionCard, 0, len(parsed.Versions)),
	}
	if detail.Name == "" {
		detail.Name = entry.Name
	}

	recommended := ""
	if rec, ok := parsed.RecommendedVersion(); ok {
		recommended = rec.Version
	}
	for i := range parsed.Versions {
		v := &parsed.Versions[i]
		card := VersionCard{
			Version:     v.Version,
			Label:       v.DisplayLabel(),
			ReleasedAt:  v.ReleasedAt,
			Recommended: v.Version == recommended,
			PostNotes:   v.PostNotes,
		}
		if plat, ok := v.PlatformFor(runtime.GOOS, runtime.GOARCH); ok {
			card.Supported = true
			card.SizeBytes = plat.Size
			card.InstallKind = string(plat.InstallKind)
		}
		if v.Verify != nil {
			card.VerifyCommand = v.Verify.Command
			card.VerifyArgs = v.Verify.Args
		}
		detail.Versions = append(detail.Versions, card)
	}

	st, derr := app.Detect(context.Background(), app.DetectRequest{
		Key:       k,
		EnvRoot:   c.cfg.EnvRoot,
		Component: parsed,
		PathValue: c.cfg.PathValue,
	})
	if derr != nil {
		detail.Status = ComponentStatus{
			State:    string(app.StateBroken),
			Notes:    []string{derr.Error()},
			Versions: make([]VersionStatus, 0),
		}
	} else {
		detail.Status = statusDTO(st)
	}
	return detail, nil
}

// statusDTO 把 detect 的结果转成前端可序列化的结构。
func statusDTO(st app.ComponentStatus) ComponentStatus {
	out := ComponentStatus{
		State:         string(st.State),
		ActiveVersion: st.ActiveVersion,
		ActiveDir:     st.ActiveDir,
		ExternalPath:  st.ExternalPath,
		Notes:         st.Notes,
		Versions:      make([]VersionStatus, 0, len(st.Versions)),
	}
	for _, v := range st.Versions {
		out.Versions = append(out.Versions, VersionStatus{
			Version:  v.Version,
			Dir:      v.Dir,
			State:    string(v.State),
			Verified: v.Verified,
			Active:   v.Active,
		})
	}
	return out
}

// VerifyInstall 对已安装组件重新执行自检与冒烟验证。
//
// 失败：缺少组件名、组件不存在、没有自管安装、清单缺少自检定义、命令执行失败。
// 副作用：只读安装目录并启动验证子进程；不重新下载、不改环境变量。
func (s *Service) VerifyInstall(key, version string) (VerifyResult, error) {
	k := strings.TrimSpace(key)
	if k == "" {
		return VerifyResult{}, fmt.Errorf("%w: 缺少组件名", ErrInvalidOptions)
	}
	c := s.core
	_, parsed, err := c.component(context.Background(), k)
	if err != nil {
		return VerifyResult{}, err
	}
	res, err := c.verify(context.Background(), app.VerifyRequest{
		Key:       k,
		Version:   strings.TrimSpace(version),
		EnvRoot:   c.cfg.EnvRoot,
		Component: parsed,
		PathValue: c.cfg.PathValue,
	})
	if err != nil {
		c.history(fmt.Sprintf("重新验证 %s 没有通过（原因已写入诊断信息）", k))
		c.logEvent(logging.Entry{
			Level:     logging.LevelError,
			Module:    "ui",
			Action:    "verify.failed",
			Component: k,
			Version:   version,
			Result:    "failed",
			Message:   err.Error(),
		})
		return VerifyResult{}, err
	}
	note := "通过"
	if res.VerifyVersion != "" {
		note = "通过（版本 " + res.VerifyVersion + "）"
	}
	c.history(fmt.Sprintf("重新验证 %s %s %s", k, res.Version, note))
	c.logEvent(logging.Entry{
		Level:     logging.LevelInfo,
		Module:    "ui",
		Action:    "verify.done",
		Component: k,
		Version:   res.Version,
		Result:    "ok",
		Message:   note,
		Detail:    fmt.Sprintf("smoke=%v 目录=%s", res.SmokeChecked, res.Dir),
	})
	return VerifyResult{
		Key:           res.Key,
		Version:       res.Version,
		Dir:           res.Dir,
		VerifyVersion: res.VerifyVersion,
		Output:        res.Output,
		SmokeChecked:  res.SmokeChecked,
	}, nil
}

// PrepareEditorProject 为已安装的 C/C++ 生成 VS Code 配置（可选创建练习项目）。
//
// 失败：缺少组件名/文件夹、组件不存在、组件不支持、没有自管安装、缺少工具或头文件、写盘失败。
// 副作用：在用户选择的文件夹下写入 .vscode/ 与 build/；已有同名文件备份为 .bak。
// 不修改环境变量。
func (s *Service) PrepareEditorProject(opts EditorProjectOptions) (EditorProject, error) {
	key := strings.TrimSpace(opts.Key)
	if key == "" {
		return EditorProject{}, fmt.Errorf("%w: 缺少组件名", ErrInvalidOptions)
	}
	folder := strings.TrimSpace(opts.Folder)
	if folder == "" {
		return EditorProject{}, fmt.Errorf("%w: 没有选择文件夹", ErrInvalidOptions)
	}

	c := s.core
	_, parsed, err := c.component(context.Background(), key)
	if err != nil {
		return EditorProject{}, err
	}
	res, err := app.PrepareEditorProject(context.Background(), app.EditorRequest{
		Key:           key,
		Version:       strings.TrimSpace(opts.Version),
		EnvRoot:       c.cfg.EnvRoot,
		Folder:        folder,
		CreateExample: opts.CreateExample,
		Component:     parsed,
		PathValue:     c.cfg.PathValue,
	})
	if err != nil {
		c.history("生成 VS Code 配置失败（原因已写入诊断信息）")
		c.logEvent(logging.Entry{
			Level:     logging.LevelError,
			Module:    "ui",
			Action:    "editor.failed",
			Component: key,
			Version:   strings.TrimSpace(opts.Version),
			Result:    "failed",
			Message:   err.Error(),
		})
		return EditorProject{}, err
	}
	c.history(fmt.Sprintf("生成 VS Code 配置：%s（%d 个文件）", res.Folder, len(res.Files)))
	c.logEvent(logging.Entry{
		Level:     logging.LevelInfo,
		Module:    "ui",
		Action:    "editor.generate",
		Component: key,
		Version:   res.Version,
		Result:    "ok",
		Detail:    fmt.Sprintf("文件夹=%s 备份=%d 示例=%v", res.Folder, len(res.Backups), res.Example),
	})
	return EditorProject{
		Folder:   res.Folder,
		Version:  res.Version,
		GccPath:  res.GccPath,
		Files:    res.Files,
		Backups:  res.Backups,
		Warnings: res.Warnings,
		Example:  res.Example,
	}, nil
}

// StartInstall 启动一次安装并立即返回任务信息；结果通过事件上报。
//
// 失败：缺少组件名、事件通道未就绪、已有任务在进行、组件不存在、清单读取失败。
// 副作用：启动一个后台 goroutine，可能下载安装包并修改环境变量（由 app 负责）。
func (s *Service) StartInstall(opts InstallOptions) (TaskInfo, error) {
	key := strings.TrimSpace(opts.Key)
	if key == "" {
		return TaskInfo{}, fmt.Errorf("%w: 缺少组件名", ErrInvalidOptions)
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

	// 先取到清单再启动 goroutine：清单缺失/哈希不符属于"还没开始就失败"，
	// 应该同步返回给前端，而不是发一个失败事件。
	raw, _, err := c.component(ctx, key)
	if err != nil {
		cancel()
		c.finish(id)
		return TaskInfo{}, err
	}
	if ctx.Err() != nil {
		c.finish(id)
		return TaskInfo{}, ctx.Err()
	}

	c.history(fmt.Sprintf("开始安装 %s（%s）", key, versionLabel(info.Version)))
	c.logEvent(logging.Entry{
		Level:     logging.LevelInfo,
		Module:    "ui",
		Action:    "install.start",
		Component: key,
		Version:   info.Version,
		Result:    "started",
	})
	go c.runInstall(ctx, cancel, info, opts, raw)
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

// catalogLocked 加载并缓存索引；调用方必须持有 catalogMu。
func (c *core) catalogLocked(ctx context.Context) (*app.Catalog, error) {
	if c.catalog != nil {
		return c.catalog, nil
	}
	cat, err := app.LoadCatalog(ctx, c.cfg.IndexSource, c.httpClient())
	if err != nil {
		return nil, err
	}
	c.catalog = cat
	return cat, nil
}

// component 加载并缓存组件清单；可能发起网络请求，因此单独用 catalogMu 保护。
func (c *core) component(ctx context.Context, key string) ([]byte, *component.Component, error) {
	c.catalogMu.Lock()
	defer c.catalogMu.Unlock()

	cat, err := c.catalogLocked(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("读取组件目录失败：%w", err)
	}
	return c.componentLocked(ctx, cat, key)
}

// componentLocked 调用方必须持有 catalogMu。
func (c *core) componentLocked(ctx context.Context, cat *app.Catalog, key string) ([]byte, *component.Component, error) {
	if cached, ok := c.components[key]; ok {
		return cached.raw, cached.parsed, nil
	}
	raw, parsed, err := cat.Component(ctx, key)
	if err != nil {
		return nil, nil, err
	}
	c.components[key] = cachedComponent{raw: raw, parsed: parsed}
	return raw, parsed, nil
}

// runInstall 执行一次安装并把结果转成事件。
//
// 失败：错误通过 EventFailed 上报；上下文取消通过 EventCancelled 上报。
// 副作用：调用 app.InstallFromManifest（下载、解压、写环境变量）。
func (c *core) runInstall(ctx context.Context, cancel context.CancelFunc, info TaskInfo, opts InstallOptions, raw []byte) {
	currentPhase := string(app.PhasePrepare)
	started := time.Now()
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			c.finish(info.ID)
			c.history(fmt.Sprintf("安装 %s 时发生内部错误（原因已写入诊断信息）", info.Key))
			c.logEvent(logging.Entry{
				Level:     logging.LevelError,
				Module:    "ui",
				Action:    "install.panic",
				Component: info.Key,
				Version:   info.Version,
				Result:    "failed",
				Message:   fmt.Sprint(r),
			})
			c.emitEvent(EventFailed, Failure{
				TaskID:  info.ID,
				Key:     info.Key,
				Phase:   currentPhase,
				Message: fmt.Sprintf("安装过程中发生内部错误：%v", r),
			})
		}
	}()

	req := app.InstallRequest{
		Key:             info.Key,
		Version:         info.Version,
		EnvRoot:         c.cfg.EnvRoot,
		Downloads:       c.cfg.Downloads,
		BackupDir:       c.cfg.BackupDir,
		Client:          c.httpClient(),
		Force:           opts.Force,
		OnDownloadEvent: func(e app.DownloadEvent) { c.logDownloadEvent(info, e) },
		OnEnvChange:     func(ch app.EnvChange, err error) { c.logEnvChange(info, ch, err) },
		OnPhase: func(p app.Phase) {
			currentPhase = string(p)
			c.history(fmt.Sprintf("%s %s", phaseLabel(p), info.Key))
			c.logEvent(logging.Entry{
				Level:     logging.LevelInfo,
				Module:    "ui",
				Action:    "install.phase",
				Component: info.Key,
				Version:   info.Version,
				Result:    currentPhase,
			})
			c.emitEvent(EventPhase, PhaseEvent{
				TaskID: info.ID,
				Key:    info.Key,
				Phase:  currentPhase,
			})
		},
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

	res, err := c.install(ctx, req, raw)
	if err != nil {
		c.finish(info.ID)
		if errors.Is(err, context.Canceled) {
			c.history(fmt.Sprintf("已取消安装 %s", info.Key))
			c.logEvent(logging.Entry{
				Level:      logging.LevelInfo,
				Module:     "ui",
				Action:     "install.cancel",
				Component:  info.Key,
				Version:    info.Version,
				DurationMS: time.Since(started).Milliseconds(),
				Result:     "cancelled",
				ErrorClass: "用户取消",
			})
			c.emitEvent(EventCancelled, Cancelled{
				TaskID: info.ID,
				Key:    info.Key,
				Phase:  currentPhase,
			})
			return
		}
		c.history(fmt.Sprintf("安装 %s 失败（原因已写入诊断信息）", info.Key))
		c.logEvent(logging.Entry{
			Level:      logging.LevelError,
			Module:     "ui",
			Action:     "install.failed",
			Component:  info.Key,
			Version:    info.Version,
			DurationMS: time.Since(started).Milliseconds(),
			Result:     "failed",
			Message:    err.Error(),
		})
		c.emitEvent(EventFailed, Failure{
			TaskID:  info.ID,
			Key:     info.Key,
			Phase:   currentPhase,
			Message: err.Error(),
		})
		return
	}

	c.finish(info.ID)
	envNote := "未修改环境变量"
	if res.EnvChanged {
		envNote = "已更新环境变量（已备份）"
	}
	c.history(fmt.Sprintf("已安装 %s %s，自检版本 %s，%s", res.Component, res.Version, res.VerifyVersion, envNote))
	c.logEvent(logging.Entry{
		Level:      logging.LevelInfo,
		Module:     "ui",
		Action:     "install.done",
		Component:  res.Component,
		Version:    res.Version,
		DurationMS: time.Since(started).Milliseconds(),
		Result:     "ok",
		Detail:     fmt.Sprintf("自检版本=%s 备份=%s 目录=%s", res.VerifyVersion, res.BackupFile, res.Dir),
	})
	c.emitEvent(EventDone, Done{
		TaskID: info.ID,
		Key:    info.Key,
		Result: InstallResult{
			Key:           res.Component,
			Version:       res.Version,
			Dir:           res.Dir,
			Verified:      res.Verified,
			VerifyVersion: res.VerifyVersion,
			VerifyOutput:  res.VerifyOutput,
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

// history 写一条人话操作记录；日志失败不影响主流程。
func (c *core) history(text string) {
	if c.log != nil {
		_ = c.log.History(text)
	}
}

// logEvent 写一条诊断日志；日志失败不影响主流程。
func (c *core) logEvent(e logging.Entry) {
	if c.log != nil {
		_ = c.log.Log(e)
	}
}

// logDownloadEvent 把下载引擎的内部事件转成结构化日志。
func (c *core) logDownloadEvent(info TaskInfo, e app.DownloadEvent) {
	level := logging.LevelInfo
	switch e.Kind {
	case app.DownloadEventAttemptFailed, app.DownloadEventChecksumFailed, app.DownloadEventFailed:
		level = logging.LevelWarn
	}
	c.logEvent(logging.Entry{
		Level:     level,
		Module:    "download",
		Action:    e.Kind,
		Component: info.Key,
		Version:   info.Version,
		Result:    e.Kind,
		Message:   e.Message,
		Detail: fmt.Sprintf("mirror=%s attempt=%d downloaded=%d total=%d",
			e.Mirror, e.Attempt, e.Downloaded, e.Total),
	})
}

// logEnvChange 记录环境变量变更的备份、广播与回读结果（不记录完整 PATH）。
func (c *core) logEnvChange(info TaskInfo, ch app.EnvChange, err error) {
	if strings.TrimSpace(ch.Component) == "" {
		return
	}
	level := logging.LevelInfo
	result := "applied"
	message := "环境变量已更新"
	if err != nil {
		level = logging.LevelWarn
		result = "failed"
		message = err.Error()
	}
	c.logEvent(logging.Entry{
		Level:     level,
		Module:    "envvar",
		Action:    "apply",
		Component: ch.Component,
		Version:   info.Version,
		Result:    result,
		Message:   message,
		Detail: fmt.Sprintf("backup=%s old_path=%s new_path=%s rc=%s broadcast=%v readback=%v",
			ch.BackupFile,
			logging.SummarizeValue(ch.OldPath),
			logging.SummarizeValue(ch.NewPath),
			ch.RcFile,
			ch.Broadcasted,
			ch.ReadBackOK,
		),
	})
}

// versionLabel 把请求里的空版本解释为推荐版本。
func versionLabel(version string) string {
	if strings.TrimSpace(version) == "" {
		return "推荐版本"
	}
	return "版本 " + strings.TrimSpace(version)
}

// phaseLabel 返回安装阶段的中文说明。
func phaseLabel(p app.Phase) string {
	switch p {
	case app.PhaseDownload:
		return "正在下载"
	case app.PhaseExtract:
		return "正在解压"
	case app.PhaseVerify:
		return "正在检查"
	case app.PhaseConfigure:
		return "正在设置环境变量"
	default:
		return "正在准备"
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

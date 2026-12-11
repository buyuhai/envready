// 本文件负责：检测某个组件在本机的实际状态（未安装 / 已装可用 / 待验证 / 有问题）。
// 边界：只读——不创建目录、不写环境变量、不执行安装或自检命令。
//
// 检测顺序（设计文档 05 / 13）：
//  1. 读取 <ENV_ROOT>/.active.json（目前只读；写入与版本切换尚未实现）；
//  2. 扫描 <ENV_ROOT>/<key>/<version>，读取 .envready-install.json；
//  3. 比较用户 PATH，推断激活版本，并发现指向不存在目录的残留项；
//  4. 若没有任何自管版本，尝试在 PATH 中寻找组件命令，标记为"已装待验证"。
//
// 已知限制：不探测"常见安装路径"（如 Program Files）；该类信息需要清单提供
// 每组件/每平台的候选路径（detect_hints），当前清单 schema 尚未包含。

package detect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/buyuhai/envready/internal/component"
	"github.com/buyuhai/envready/internal/envvar"
	"github.com/buyuhai/envready/internal/install"
)

// ErrInvalidRequest 表示检测参数不合法。
var ErrInvalidRequest = errors.New("检测参数不合法")

// State 是组件在界面上的四种状态。
type State string

const (
	// StateNotInstalled 表示未安装。
	StateNotInstalled State = "notInstalled"
	// StateReady 表示已安装且验证通过。
	StateReady State = "ready"
	// StateUnverified 表示目录存在但未验证，或只检测到系统里已有命令。
	StateUnverified State = "unverified"
	// StateBroken 表示目录存在但缺少关键文件，或环境指向了不存在的路径。
	StateBroken State = "broken"
)

// Request 描述一次检测。
type Request struct {
	// Key 是组件标识。
	Key string
	// EnvRoot 是环境根目录。
	EnvRoot string
	// Component 为 nil 时只做基础检测（目录 / 安装记录 / PATH）；
	// 提供时可额外检查关键命令是否存在，并识别外部安装。
	Component *component.Component
	// PathValue 为空时读取用户 PATH；测试或诊断可注入。
	PathValue string
}

// VersionStatus 是单个已安装版本的状态。
type VersionStatus struct {
	Version     string
	Dir         string
	State       State
	Verified    bool
	Active      bool
	InstalledAt time.Time
}

// Result 是一次组件检测的完整结果。
type Result struct {
	Key           string
	State         State
	ActiveVersion string
	ActiveDir     string
	ExternalPath  string
	Versions      []VersionStatus
	Notes         []string
}

// Detect 检测组件状态。
//
// 失败：参数非法、环境根读取失败、上下文取消。
// 副作用：只读；可能读取注册表中的用户 PATH（Windows）。
func Detect(ctx context.Context, req Request) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	key := strings.TrimSpace(req.Key)
	if key == "" {
		return Result{}, fmt.Errorf("%w: 缺少组件名", ErrInvalidRequest)
	}
	envRoot := strings.TrimSpace(req.EnvRoot)
	if envRoot == "" {
		return Result{}, fmt.Errorf("%w: 缺少环境根目录", ErrInvalidRequest)
	}
	if err := component.ValidKey(key); err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	res := Result{Key: key, Versions: make([]VersionStatus, 0)}

	active, activeNotes := readActiveVersion(envRoot, key)
	res.Notes = append(res.Notes, activeNotes...)

	pathValue, pathErr := resolvePath(req.PathValue)
	if pathErr != nil {
		res.Notes = append(res.Notes, "读取用户 PATH 失败："+pathErr.Error())
	}

	versions, scanNotes, err := scanVersions(ctx, envRoot, key, req.Component)
	if err != nil {
		return Result{}, err
	}
	res.Versions = versions
	res.Notes = append(res.Notes, scanNotes...)

	activeMissing := false
	if active != "" && findVersion(versions, active) == nil {
		activeMissing = true
		res.Notes = append(res.Notes, fmt.Sprintf("激活记录指向的版本不存在：%s", active))
	}

	res.ActiveVersion, res.ActiveDir = chooseActive(versions, active, pathValue)
	for i := range res.Versions {
		if res.Versions[i].Version == res.ActiveVersion {
			res.Versions[i].Active = true
		}
	}

	if len(versions) == 0 && req.Component != nil && !activeMissing {
		if p, cmd := findExternal(req.Component, pathValue); p != "" {
			res.ExternalPath = p
			res.State = StateUnverified
			res.Notes = append(res.Notes, fmt.Sprintf("检测到系统里已有 %s（未验证）：%s", cmd, p))
			return res, nil
		}
	}

	res.State = aggregateState(versions, res.ActiveVersion, activeMissing, pathValue, envRoot, key, &res.Notes)
	return res, nil
}

// readActiveVersion 读取 <ENV_ROOT>/.active.json 中该组件的激活版本。
// 文件不存在是正常情况；损坏或读取失败会转成 Notes，不中断检测。
func readActiveVersion(envRoot, key string) (string, []string) {
	raw, err := os.ReadFile(filepath.Join(envRoot, ".active.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", []string{"读取激活记录失败：" + err.Error()}
	}
	var active map[string]string
	if err := json.Unmarshal(raw, &active); err != nil {
		return "", []string{"激活记录损坏：" + err.Error()}
	}
	return strings.TrimSpace(active[key]), nil
}

// resolvePath 返回用于检测的 PATH 值。
func resolvePath(injected string) (string, error) {
	if strings.TrimSpace(injected) != "" {
		return injected, nil
	}
	return envvar.ReadPath()
}

// scanVersions 扫描环境根下的版本目录并读取安装记录。
func scanVersions(ctx context.Context, envRoot, key string, spec *component.Component) ([]VersionStatus, []string, error) {
	root := filepath.Join(envRoot, key)
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("读取组件目录失败: %w", err)
	}

	versions := make([]VersionStatus, 0, len(entries))
	var notes []string
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			// .staging-* 等未完成目录不参与状态判断
			continue
		}

		dir := filepath.Join(root, name)
		vs := VersionStatus{Version: name, Dir: dir}

		rec, rerr := install.ReadRecord(dir)
		if rerr == nil {
			vs.Verified = rec.Verified
			vs.InstalledAt = rec.InstalledAt
			if rec.Version != "" && rec.Version != name {
				notes = append(notes, fmt.Sprintf("%s 的安装记录版本是 %s，与目录名不一致", name, rec.Version))
			}
		} else if !errors.Is(rerr, fs.ErrNotExist) {
			notes = append(notes, fmt.Sprintf("读取 %s 的安装记录失败：%v", name, rerr))
		}

		if spec != nil {
			v, ok := spec.Version(name)
			if !ok {
				notes = append(notes, fmt.Sprintf("清单里没有 %s 的版本 %s", key, name))
			} else if v.Verify != nil && strings.TrimSpace(v.Verify.Command) != "" {
				if _, lerr := install.LocateCommand(dir, spec.Env.Path.Dirs, v.Verify.Command); lerr != nil {
					vs.State = StateBroken
					notes = append(notes, fmt.Sprintf("%s %s 缺少关键命令 %s", key, name, v.Verify.Command))
				}
			}
		}

		if vs.State == "" {
			if vs.Verified {
				vs.State = StateReady
			} else {
				vs.State = StateUnverified
			}
		}
		versions = append(versions, vs)
	}

	// 目录名按版本字符串倒序，便于界面展示；激活版本由 .active.json / PATH 决定。
	sort.Slice(versions, func(i, j int) bool { return versions[i].Version > versions[j].Version })
	return versions, notes, nil
}

// chooseActive 决定当前生效的版本。
// 优先级：.active.json > PATH 匹配 > 最近一个已验证明的版本 > 任意版本。
func chooseActive(versions []VersionStatus, active, pathValue string) (string, string) {
	if active != "" {
		if v := findVersion(versions, active); v != nil {
			return v.Version, v.Dir
		}
		// 记录存在但目录缺失：保留记录值，让聚合状态判为有问题。
		return active, ""
	}

	for i := range versions {
		if pathEntryUnder(pathValue, versions[i].Dir) {
			return versions[i].Version, versions[i].Dir
		}
	}

	var best *VersionStatus
	for i := range versions {
		v := &versions[i]
		if v.State != StateReady {
			continue
		}
		if best == nil || v.InstalledAt.After(best.InstalledAt) {
			best = v
		}
	}
	if best != nil {
		return best.Version, best.Dir
	}
	if len(versions) > 0 {
		return versions[0].Version, versions[0].Dir
	}
	return "", ""
}

// aggregateState 把多版本状态合并成组件状态。
func aggregateState(versions []VersionStatus, active string, activeMissing bool, pathValue, envRoot, key string, notes *[]string) State {
	if missing := pathPointsToMissing(pathValue, envRoot, key); missing != "" {
		*notes = append(*notes, fmt.Sprintf("PATH 指向不存在的环境目录：%s", missing))
		return StateBroken
	}
	if activeMissing {
		return StateBroken
	}
	if active != "" {
		if v := findVersion(versions, active); v != nil {
			return v.State
		}
	}
	for _, v := range versions {
		if v.State == StateReady {
			return StateReady
		}
	}
	for _, v := range versions {
		if v.State == StateUnverified {
			return StateUnverified
		}
	}
	for _, v := range versions {
		if v.State == StateBroken {
			return StateBroken
		}
	}
	return StateNotInstalled
}

// findVersion 按键查找版本；返回的指针指向切片元素，只读使用。
func findVersion(versions []VersionStatus, version string) *VersionStatus {
	for i := range versions {
		if versions[i].Version == version {
			return &versions[i]
		}
	}
	return nil
}

// pathPointsToMissing 找出 PATH 中指向环境根下、但已不存在的目录。
func pathPointsToMissing(pathValue, envRoot, key string) string {
	base := filepath.Join(envRoot, key)
	for _, entry := range splitPath(pathValue) {
		e := normalizePath(entry)
		if e == "" || !pathUnder(e, base) {
			continue
		}
		if _, err := os.Stat(e); errors.Is(err, fs.ErrNotExist) {
			return e
		}
	}
	return ""
}

// findExternal 在没有自管版本时，从 PATH 中寻找组件的验证命令。
// 只对当前平台支持的版本生效，避免在 macOS/Linux 上把系统 gcc 误认成 Windows 版 MinGW。
func findExternal(spec *component.Component, pathValue string) (string, string) {
	for i := range spec.Versions {
		v := &spec.Versions[i]
		if _, ok := v.PlatformFor(runtime.GOOS, runtime.GOARCH); !ok {
			continue
		}
		if v.Verify == nil {
			continue
		}
		cmd := strings.TrimSpace(v.Verify.Command)
		if cmd == "" || strings.ContainsAny(cmd, `/\`) {
			continue
		}
		if found := findInPath(pathValue, cmd); found != "" {
			return found, cmd
		}
	}
	return "", ""
}

// findInPath 在给定的 PATH 值中查找命令。
func findInPath(pathValue, command string) string {
	names := executableNames(command)
	for _, entry := range splitPath(pathValue) {
		dir := normalizePath(entry)
		if dir == "" {
			continue
		}
		for _, name := range names {
			p := filepath.Join(dir, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

// executableNames 返回命令在当前平台上的候选文件名。
func executableNames(command string) []string {
	if runtime.GOOS != "windows" {
		return []string{command}
	}
	lower := strings.ToLower(command)
	if strings.HasSuffix(lower, ".exe") || strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat") {
		return []string{command}
	}
	return []string{command + ".exe", command + ".cmd", command + ".bat", command}
}

// splitPath 按平台分隔符拆分 PATH，丢弃空项。
func splitPath(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, string(os.PathListSeparator))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// normalizePath 去掉引号与空白并清理路径。
func normalizePath(p string) string {
	s := strings.TrimSpace(p)
	s = strings.Trim(s, `"`)
	if s == "" {
		return ""
	}
	return filepath.Clean(s)
}

// samePath 比较两个规范化路径；Windows 忽略大小写。
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// pathUnder 判断 entry 是否等于 base 或位于 base 之下。
func pathUnder(entry, base string) bool {
	e, b := normalizePath(entry), normalizePath(base)
	if e == "" || b == "" {
		return false
	}
	if samePath(e, b) {
		return true
	}
	prefix := b + string(filepath.Separator)
	if runtime.GOOS == "windows" {
		return strings.HasPrefix(strings.ToLower(e), strings.ToLower(prefix))
	}
	return strings.HasPrefix(e, prefix)
}

// pathEntryUnder 判断 PATH 中是否有条目位于 dir 之下（用于推断激活版本）。
func pathEntryUnder(pathValue, dir string) bool {
	d := normalizePath(dir)
	if d == "" {
		return false
	}
	for _, entry := range splitPath(pathValue) {
		if pathUnder(normalizePath(entry), d) {
			return true
		}
	}
	return false
}

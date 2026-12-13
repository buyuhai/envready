// 本文件负责：写入两类记录——面向学生的人话操作记录，以及面向排查的结构化诊断日志。
// 边界：不决定界面怎么展示；不记录环境变量的完整值（调用方用 SummarizeValue 摘要）。
//
// 关键约束（设计文档 12）：
//   - 写入即脱敏：用户名、主机名、URL 查询串、IP 地址不落盘；
//   - 单条消息截断到 4 KB，防止异常输出刷爆磁盘；
//   - 诊断日志按天切分、单文件超过 10 MB 再切分、保留 14 天；
//   - 日志失败不能反过来让安装失败（调用方可以忽略返回的错误）。

package logging

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// HistoryFileName 是操作记录的文件名。
	HistoryFileName = "history.log"
	// appFilePrefix 是诊断日志的文件名前缀。
	appFilePrefix = "app-"
	// maxMessageBytes 是单条消息/详情的上限。
	maxMessageBytes = 4 << 10
	// defaultMaxFileBytes 是单个诊断日志文件的上限。
	defaultMaxFileBytes = 10 << 20
	// defaultRetention 是诊断日志的保留时间。
	defaultRetention = 14 * 24 * time.Hour
	// historyReadLimit 是界面一次读取的操作记录条数。
	historyReadLimit = 200
)

// Level 是诊断日志级别。
type Level string

const (
	// LevelDebug 是调试信息，默认不发；预留给后续设置项。
	LevelDebug Level = "debug"
	// LevelInfo 是正常事件。
	LevelInfo Level = "info"
	// LevelWarn 是降级但可继续的情况。
	LevelWarn Level = "warn"
	// LevelError 是失败。
	LevelError Level = "error"
)

// Entry 是一条结构化诊断记录。
type Entry struct {
	// Time 为空时使用当前时间。
	Time time.Time `json:"time"`
	// Level 为空时按 info 处理。
	Level Level `json:"level"`
	// Module 是产生日志的包或区域，例如 install / envvar。
	Module string `json:"module,omitempty"`
	// Action 是动作，例如 start / download / verify。
	Action string `json:"action,omitempty"`
	// Component 是组件 key。
	Component string `json:"component,omitempty"`
	// Version 是组件版本。
	Version string `json:"version,omitempty"`
	// DurationMS 是耗时（毫秒）。
	DurationMS int64 `json:"duration_ms,omitempty"`
	// Result 是结果，例如 ok / failed / cancelled。
	Result string `json:"result,omitempty"`
	// ErrorClass 是错误分类（网络/上游变更/磁盘/权限/用户取消/程序缺陷）。
	ErrorClass string `json:"error_class,omitempty"`
	// Message 是一句话说明。
	Message string `json:"message,omitempty"`
	// Detail 是补充细节（会被截断）。
	Detail string `json:"detail,omitempty"`
}

// HistoryEntry 是界面展示的一条操作记录。
type HistoryEntry struct {
	At   string `json:"at"`
	Text string `json:"text"`
}

// Options 是 Logger 的构造参数。
type Options struct {
	// Dir 是日志目录（通常是 <APP_ROOT>/logs）。
	Dir string
	// Now 可注入当前时间（测试用）；为空时使用 time.Now。
	Now func() time.Time
	// MaxFileBytes 是单个诊断日志文件的上限；<=0 时使用 10 MB。
	MaxFileBytes int64
	// Retention 是诊断日志保留时间；<=0 时使用 14 天。
	Retention time.Duration
	// HomeDir 可覆盖用户主目录（测试用）。
	HomeDir string
	// Hostname 可覆盖主机名（测试用）。
	Hostname string
}

// Logger 同时写操作记录与诊断日志，可被多个 goroutine 并发调用。
type Logger struct {
	mu           sync.Mutex
	dir          string
	now          func() time.Time
	maxFileBytes int64
	retention    time.Duration
	home         string
	host         string
	homeRE       *regexp.Regexp
	hostRE       *regexp.Regexp
}

// New 创建日志目录并返回 Logger。
//
// 失败：Dir 为空、目录无法创建。
// 副作用：创建日志目录（0700）。
func New(opts Options) (*Logger, error) {
	dir := strings.TrimSpace(opts.Dir)
	if dir == "" {
		return nil, errors.New("日志目录不能为空")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("创建日志目录失败：%w", err)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	maxFileBytes := opts.MaxFileBytes
	if maxFileBytes <= 0 {
		maxFileBytes = defaultMaxFileBytes
	}
	retention := opts.Retention
	if retention <= 0 {
		retention = defaultRetention
	}
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}
	host := strings.TrimSpace(opts.Hostname)
	if host == "" {
		if h, err := os.Hostname(); err == nil {
			host = h
		}
	}
	l := &Logger{
		dir:          dir,
		now:          now,
		maxFileBytes: maxFileBytes,
		retention:    retention,
		home:         home,
		host:         host,
	}
	if home != "" {
		l.homeRE = regexp.MustCompile(`(?i)` + regexp.QuoteMeta(home))
	}
	if host != "" {
		l.hostRE = regexp.MustCompile(`(?i)` + regexp.QuoteMeta(host))
	}
	return l, nil
}

// Dir 返回日志目录。
func (l *Logger) Dir() string {
	return l.dir
}

// History 追加一条人话操作记录。
//
// 失败：写盘失败。调用方可以忽略——日志失败不应影响主流程。
func (l *Logger) History(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	line := fmt.Sprintf("[%s] %s\n", l.now().Format("2006-01-02 15:04:05"), l.Redact(text))

	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(filepath.Join(l.dir, HistoryFileName), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("写入操作记录失败：%w", err)
	}
	defer func() {
		_ = f.Close()
	}()
	if _, err := f.WriteString(line); err != nil {
		return fmt.Errorf("写入操作记录失败：%w", err)
	}
	return nil
}

// Log 追加一条诊断记录。
//
// 失败：序列化或写盘失败。调用方可以忽略——日志失败不应影响主流程。
// 副作用：可能清理超过保留期的诊断日志。
func (l *Logger) Log(e Entry) error {
	if e.Time.IsZero() {
		e.Time = l.now()
	}
	if e.Level == "" {
		e.Level = LevelInfo
	}
	e.Message = truncate(l.Redact(e.Message))
	e.Detail = truncate(l.Redact(e.Detail))
	e.Component = l.Redact(e.Component)
	e.Version = l.Redact(e.Version)
	e.Result = l.Redact(e.Result)
	e.ErrorClass = l.Redact(e.ErrorClass)
	e.Module = l.Redact(e.Module)
	e.Action = l.Redact(e.Action)

	raw, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("序列化诊断日志失败：%w", err)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanupLocked()
	path := l.diagnosticFileLocked(e.Time)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("写入诊断日志失败：%w", err)
	}
	defer func() {
		_ = f.Close()
	}()
	if _, err := f.Write(append(raw, '\n')); err != nil {
		return fmt.Errorf("写入诊断日志失败：%w", err)
	}
	return nil
}

// HistoryEntries 返回最近的操作记录（最多 limit 条）。
//
// 失败：读取失败。文件不存在时返回空列表与 nil。
func (l *Logger) HistoryEntries(limit int) ([]HistoryEntry, error) {
	if limit <= 0 {
		limit = historyReadLimit
	}
	raw, err := os.ReadFile(filepath.Join(l.dir, HistoryFileName))
	if errors.Is(err, os.ErrNotExist) {
		return make([]HistoryEntry, 0), nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取操作记录失败：%w", err)
	}

	lines := strings.Split(strings.TrimRight(string(raw), "\r\n"), "\n")
	start := 0
	if len(lines) > limit {
		start = len(lines) - limit
	}
	out := make([]HistoryEntry, 0, len(lines)-start)
	for _, line := range lines[start:] {
		entry, ok := parseHistoryLine(line)
		if ok {
			out = append(out, entry)
		}
	}
	return out, nil
}

// Tail 返回最近的诊断日志行（已脱敏）。
//
// 失败：读取失败。日志不存在时返回空列表与 nil。
func (l *Logger) Tail(limit int) ([]string, error) {
	if limit <= 0 {
		limit = 200
	}
	paths, err := filepath.Glob(filepath.Join(l.dir, appFilePrefix+"*.log"))
	if err != nil {
		return nil, fmt.Errorf("查找诊断日志失败：%w", err)
	}
	sort.Strings(paths)

	lines := make([]string, 0, limit)
	for i := len(paths) - 1; i >= 0 && len(lines) < limit; i-- {
		fileLines, err := readTail(paths[i], limit-len(lines))
		if err != nil {
			return nil, err
		}
		lines = append(fileLines, lines...)
	}
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines, nil
}

// Redact 去除文本中的用户名、主机名、URL 查询串与 IP 地址。
func (l *Logger) Redact(text string) string {
	if text == "" {
		return ""
	}
	if l.homeRE != nil {
		text = l.homeRE.ReplaceAllString(text, "<user>")
	}
	if l.hostRE != nil {
		text = l.hostRE.ReplaceAllString(text, "<host>")
	}
	text = redactURLs(text)
	text = ipv4RE.ReplaceAllString(text, "<ip>")
	return text
}

// SummarizeValue 把可能含隐私的环境变量值变成可写日志的摘要。
// 只保留长度与最后两个路径片段，不记录完整值。
func SummarizeValue(value string) string {
	v := strings.TrimSpace(value)
	if v == "" {
		return "空"
	}
	parts := strings.FieldsFunc(v, func(r rune) bool { return r == ';' || r == ':' })
	kept := make([]string, 0, 2)
	for i := len(parts) - 1; i >= 0 && len(kept) < 2; i-- {
		if p := strings.TrimSpace(parts[i]); p != "" {
			kept = append([]string{p}, kept...)
		}
	}
	return fmt.Sprintf("长度 %d，末尾：%s", len(v), strings.Join(kept, string(os.PathListSeparator)))
}

var (
	urlRE  = regexp.MustCompile(`https?://[^\s"'<>()]+`)
	ipv4RE = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
)

// redactURLs 删除 URL 的查询串、片段与用户信息。
func redactURLs(text string) string {
	return urlRE.ReplaceAllStringFunc(text, func(raw string) string {
		u, err := urlParse(raw)
		if err != nil {
			return raw
		}
		return u
	})
}

// urlParse 删除 URL 的查询串、片段与用户信息。
func urlParse(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.String(), nil
}

// diagnosticFileLocked 返回当前应写入的诊断日志路径；调用方必须持有锁。
func (l *Logger) diagnosticFileLocked(now time.Time) string {
	day := now.Format("20060102")
	base := filepath.Join(l.dir, fmt.Sprintf("%s%s.log", appFilePrefix, day))
	if info, err := os.Stat(base); err == nil && info.Size() >= l.maxFileBytes {
		for i := 1; i < 1000; i++ {
			candidate := filepath.Join(l.dir, fmt.Sprintf("%s%s-%d.log", appFilePrefix, day, i))
			info, err := os.Stat(candidate)
			if errors.Is(err, os.ErrNotExist) {
				return candidate
			}
			if err == nil && info.Size() < l.maxFileBytes {
				return candidate
			}
		}
	}
	return base
}

// cleanupLocked 删除超过保留期的诊断日志；调用方必须持有锁。
func (l *Logger) cleanupLocked() {
	cutoff := l.now().Add(-l.retention)
	paths, err := filepath.Glob(filepath.Join(l.dir, appFilePrefix+"*.log"))
	if err != nil {
		return
	}
	for _, p := range paths {
		day, ok := fileDay(filepath.Base(p))
		if !ok {
			continue
		}
		if day.Before(cutoff) {
			_ = os.Remove(p)
		}
	}
}

// fileDay 从诊断日志文件名解析日期。
func fileDay(name string) (time.Time, bool) {
	if !strings.HasPrefix(name, appFilePrefix) || !strings.HasSuffix(name, ".log") {
		return time.Time{}, false
	}
	rest := strings.TrimSuffix(strings.TrimPrefix(name, appFilePrefix), ".log")
	datePart := rest
	if i := strings.Index(rest, "-"); i >= 0 {
		datePart = rest[:i]
	}
	day, err := time.ParseInLocation("20060102", datePart, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return day, true
}

// parseHistoryLine 解析 `[2006-01-02 15:04:05] 文本`。
func parseHistoryLine(line string) (HistoryEntry, bool) {
	line = strings.TrimRight(line, "\r")
	if !strings.HasPrefix(line, "[") {
		return HistoryEntry{}, false
	}
	end := strings.Index(line, "]")
	if end < 0 {
		return HistoryEntry{}, false
	}
	at := strings.TrimSpace(line[1:end])
	text := strings.TrimSpace(line[end+1:])
	if at == "" || text == "" {
		return HistoryEntry{}, false
	}
	return HistoryEntry{At: at, Text: text}, true
}

// readTail 读取文件最后 limit 行。
func readTail(path string, limit int) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("读取诊断日志失败：%w", err)
	}
	defer func() {
		_ = f.Close()
	}()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
	lines := make([]string, 0, limit)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
		if len(lines) > limit {
			lines = lines[1:]
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取诊断日志失败：%w", err)
	}
	return lines, nil
}

// truncate 把文本截断到 maxMessageBytes，并避免切断 UTF-8 字符。
func truncate(text string) string {
	if len(text) <= maxMessageBytes {
		return text
	}
	cut := maxMessageBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…[已截断]"
}

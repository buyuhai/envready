package logging

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testLogger(t *testing.T, maxFileBytes int64) *Logger {
	t.Helper()
	now := time.Date(2026, 12, 11, 10, 30, 0, 0, time.Local)
	l, err := New(Options{
		Dir:          t.TempDir(),
		Now:          func() time.Time { return now },
		MaxFileBytes: maxFileBytes,
		HomeDir:      `C:\Users\testuser`,
		Hostname:     "testhost",
	})
	if err != nil {
		t.Fatalf("New 失败：%v", err)
	}
	return l
}

func TestNewRequiresDir(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("空目录应失败")
	}
}

func TestHistoryRoundTripAndRedaction(t *testing.T) {
	l := testLogger(t, 0)
	text := `打开 C:\Users\testuser\code，连接 https://example.com/path?token=secret&x=1，主机 testhost，IP 192.168.1.10`
	if err := l.History(text); err != nil {
		t.Fatalf("History 失败：%v", err)
	}

	raw, err := os.ReadFile(filepath.Join(l.Dir(), HistoryFileName))
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, bad := range []string{"testuser", "testhost", "secret", "192.168.1.10"} {
		if strings.Contains(got, bad) {
			t.Errorf("日志未脱敏，包含 %q：%s", bad, got)
		}
	}
	for _, want := range []string{"<user>", "<host>", "https://example.com/path", "<ip>"} {
		if !strings.Contains(got, want) {
			t.Errorf("日志缺少 %q：%s", want, got)
		}
	}

	entries, err := l.HistoryEntries(10)
	if err != nil {
		t.Fatalf("HistoryEntries 失败：%v", err)
	}
	if len(entries) != 1 || entries[0].At != "2026-12-11 10:30:00" {
		t.Fatalf("记录不符：%+v", entries)
	}
	if strings.Contains(entries[0].Text, "secret") {
		t.Errorf("记录未脱敏：%s", entries[0].Text)
	}
}

func TestHistoryEntriesLimit(t *testing.T) {
	l := testLogger(t, 0)
	for _, text := range []string{"一", "二", "三"} {
		if err := l.History(text); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := l.HistoryEntries(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Text != "二" || entries[1].Text != "三" {
		t.Fatalf("记录 = %+v", entries)
	}
}

func TestLogJSONLAndTruncation(t *testing.T) {
	l := testLogger(t, 0)
	detail := strings.Repeat("a", maxMessageBytes+100)
	if err := l.Log(Entry{
		Level:     LevelWarn,
		Module:    "install",
		Action:    "download",
		Component: "mingw",
		Version:   "16.2.0",
		Result:    "failed",
		Message:   "连接 https://example.com/file.zip?token=secret 失败",
		Detail:    detail,
	}); err != nil {
		t.Fatalf("Log 失败：%v", err)
	}

	paths, err := filepath.Glob(filepath.Join(l.Dir(), "app-*.log"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("诊断日志文件 = %v, err=%v", paths, err)
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var got Entry
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("JSONL 不合法：%v\n%s", err, raw)
	}
	if got.Level != LevelWarn || got.Component != "mingw" || got.Version != "16.2.0" {
		t.Fatalf("字段不符：%+v", got)
	}
	if strings.Contains(got.Message, "secret") {
		t.Errorf("消息未脱敏：%s", got.Message)
	}
	if !strings.HasSuffix(got.Detail, "…[已截断]") {
		t.Errorf("详情未截断：长度 %d", len(got.Detail))
	}
}

func TestTailLimit(t *testing.T) {
	l := testLogger(t, 0)
	for _, msg := range []string{"a", "b", "c"} {
		if err := l.Log(Entry{Message: msg}); err != nil {
			t.Fatal(err)
		}
	}
	lines, err := l.Tail(2)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || !strings.Contains(lines[0], `"message":"b"`) || !strings.Contains(lines[1], `"message":"c"`) {
		t.Fatalf("Tail = %v", lines)
	}
}

func TestRetentionRemovesOldFiles(t *testing.T) {
	l := testLogger(t, 0)
	old := filepath.Join(l.Dir(), "app-20250101.log")
	if err := os.WriteFile(old, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.Log(Entry{Message: "new"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("旧日志未被清理：%v", err)
	}
}

func TestRotationBySize(t *testing.T) {
	l := testLogger(t, 10)
	if err := l.Log(Entry{Message: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Log(Entry{Message: "second"}); err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(l.Dir(), "app-*.log"))
	if err != nil || len(paths) != 2 {
		t.Fatalf("轮转文件 = %v, err=%v", paths, err)
	}
}

func TestSummarizeValue(t *testing.T) {
	got := SummarizeValue(`C:\tools\mingw\bin;D:\envs\python\Scripts`)
	if !strings.Contains(got, "长度") || !strings.Contains(got, "python") {
		t.Fatalf("摘要 = %q", got)
	}
	if SummarizeValue("") != "空" {
		t.Fatalf("空值摘要 = %q", SummarizeValue(""))
	}
}

func TestFileDay(t *testing.T) {
	day, ok := fileDay("app-20261211-2.log")
	if !ok || day.Format("20060102") != "20261211" {
		t.Fatalf("fileDay = %v, %v", day, ok)
	}
	if _, ok := fileDay("history.log"); ok {
		t.Fatal("history.log 不应被当作诊断日志")
	}
}

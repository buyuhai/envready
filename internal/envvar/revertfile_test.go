package envvar

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRevertFileMissing(t *testing.T) {
	if err := RevertFile(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("不存在的备份文件应失败")
	}
}

func TestRevertFileInvalidJSON(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(p, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RevertFile(p); err == nil {
		t.Fatal("损坏的备份文件应失败")
	}
}

func TestRevertFileMissingComponent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "empty.json")
	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RevertFile(p); err == nil {
		t.Fatal("缺少组件标识的备份应失败")
	}
}

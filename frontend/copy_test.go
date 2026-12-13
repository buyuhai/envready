// 本文件负责：检查面向学生的界面文案没有退回技术黑话，并守住最基本的可访问性标记。
//
// 为什么用测试而不是人工检查：文案会随着功能不断增加；一旦禁用词混进来，
// 不写代码的人很难在评审时发现。这里只做保守的精确匹配，避免误报。

package frontend

import (
	"io/fs"
	"strings"
	"testing"
)

// TestUserFacingCopyAvoidsJargon 检查禁用词与基础可访问性标记。
func TestUserFacingCopyAvoidsJargon(t *testing.T) {
	files := []string{"index.html", "assets/app.js"}
	banned := []string{
		"用户需要",
		"配置失败",
		"是否继续",
		"处理中…",
		"httperror",
		"ssl:",
		"stack trace",
		"panic:",
	}
	for _, name := range files {
		raw, err := fs.ReadFile(Assets, name)
		if err != nil {
			t.Fatalf("读取 %s 失败：%v", name, err)
		}
		text := strings.ToLower(string(raw))
		for _, word := range banned {
			if strings.Contains(text, word) {
				t.Errorf("%s 包含禁用文案 %q", name, word)
			}
		}
	}

	raw, err := fs.ReadFile(Assets, "index.html")
	if err != nil {
		t.Fatal(err)
	}
	html := string(raw)
	for _, want := range []string{
		`aria-live="polite"`,
		`role="alert"`,
		`aria-label="安装进度"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html 缺少可访问性标记 %s", want)
		}
	}
}

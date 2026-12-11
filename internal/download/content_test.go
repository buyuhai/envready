// 本文件负责：HTML 响应识别的单元测试。
// 依据设计文档 06 的实测结论：不少站点对不存在的路径返回 200 + 一张 HTML 错误页。

package download

import "testing"

// TestIsHTMLResponse 覆盖内容类型与正文特征两条判定路径。
func TestIsHTMLResponse(t *testing.T) {
	cases := []struct {
		name string
		ct   string
		head []byte
		want bool
	}{
		{"Content-Type 是 text/html", "text/html; charset=utf-8", nil, true},
		{"Content-Type 是 xhtml", "application/xhtml+xml", nil, true},
		{"正文以 <!DOCTYPE html> 开头", "", []byte("<!DOCTYPE html><html><body>Not Found"), true},
		{"正文小写 doctype", "", []byte("<!doctype html>"), true},
		{"正文以 <html 开头", "", []byte("<html>\n<head>"), true},
		{"带 UTF-8 BOM 与空白的 HTML", "", []byte("\xEF\xBB\xBF \r\n <html>"), true},
		{"zip 魔术字节", "application/zip", []byte("PK\x03\x04"), false},
		{"7z 魔术字节", "application/octet-stream", []byte("7z\xbc\xaf\x27\x1c"), false},
		{"空内容", "", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isHTMLResponse(tc.ct, tc.head); got != tc.want {
				t.Errorf("isHTMLResponse(%q, %q) = %v, 期望 %v", tc.ct, tc.head, got, tc.want)
			}
		})
	}
}

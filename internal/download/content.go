// 本文件负责：识别"200 + HTML 错误页"这种伪装成功的响应。
// 边界：只回答"这看起来是不是 HTML"，不判断格式是否正确（那是 archive 的职责）。
//
// 为什么需要：设计文档 06 的实测结论——多个站点对不存在的路径返回 200 和一张
// "未找到"的 HTML 页面。若只按状态码判可用，镜像探测会把这种地址当成功，
// 等到正文下载完、算完 SHA-256 才失败，白白浪费一次流量。

package download

import (
	"bytes"
	"strings"
)

// htmlSniffBytes 是判断 HTML 需要读取的字节数。
const htmlSniffBytes = 512

// isHTMLResponse 判断响应是否为 HTML（错误页）。
//
// 判定顺序：先看 Content-Type，再看正文开头。两者任一命中即视为 HTML——
// 宁可误判为 HTML 而换镜像，也不要把一张错误页当成安装包。
func isHTMLResponse(contentType string, head []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "application/xhtml") {
		return true
	}
	return looksLikeHTML(head)
}

// looksLikeHTML 检查正文开头是否是 HTML 文档。
func looksLikeHTML(head []byte) bool {
	trimmed := bytes.TrimLeft(bytes.TrimPrefix(head, []byte{0xEF, 0xBB, 0xBF}), " \t\r\n")
	lower := bytes.ToLower(trimmed)
	if len(lower) == 0 {
		return false
	}
	markers := [][]byte{
		[]byte("<!doctype html"),
		[]byte("<html"),
		[]byte("<head"),
		[]byte("<body"),
		[]byte("<?xml"),
	}
	for _, m := range markers {
		if bytes.HasPrefix(lower, m) {
			return true
		}
	}
	return false
}

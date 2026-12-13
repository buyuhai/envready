// 本文件负责：确认界面资源确实被编译进二进制。
//
// 为什么值得单独测：embed 指令漏列目录时编译不会失败，但运行时窗口会白屏，
// 而白屏正是"看起来启动了、其实没内容"的典型故障（设计文档 03 的健康检查也关注它）。

package frontend

import (
	"io/fs"
	"testing"
)

// TestAssetsContainShell 检查入口页面与样式/脚本都在嵌入文件系统里。
func TestAssetsContainShell(t *testing.T) {
	for _, name := range []string{"index.html", "assets/app.css", "assets/app.js"} {
		if _, err := fs.Stat(Assets, name); err != nil {
			t.Errorf("界面资源 %s 未被 embed：%v", name, err)
		}
	}
}

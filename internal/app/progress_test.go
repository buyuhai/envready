// 本文件负责：app.Progress 与 download.Progress 之间的适配测试。

package app

import (
	"testing"

	"github.com/buyuhai/envready/internal/download"
)

// TestAdaptProgress 检查 nil 与字段映射。
func TestAdaptProgress(t *testing.T) {
	if adaptProgress(nil) != nil {
		t.Fatal("nil 回调应保持 nil，避免下载引擎做无意义的上报")
	}

	var got Progress
	fn := adaptProgress(func(p Progress) { got = p })
	fn(download.Progress{
		Downloaded:   12,
		Total:        34,
		UnknownTotal: true,
		Mirror:       "https://example.com/x",
	})

	want := Progress{Downloaded: 12, Total: 34, UnknownTotal: true, Mirror: "https://example.com/x"}
	if got != want {
		t.Errorf("适配结果 = %+v, 期望 %+v", got, want)
	}
}

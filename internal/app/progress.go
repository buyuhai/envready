// 本文件负责：定义面向调用方的下载进度类型，并在内部适配 download 包的回调。
// 边界：只做字段搬运，不计算百分比、不决定何时上报。
//
// 为什么不让上层直接用 download.Progress：ui 与 CLI 只需要"已下载 / 总量 / 是否未知"，
// 不应该为了一个回调类型直接依赖下载引擎的实现包（依赖方向见设计文档 01）。

package app

import "github.com/buyuhai/envready/internal/download"

// Progress 是一次下载进度。
type Progress struct {
	// Downloaded 是已下载字节数（含续传前已有的部分）。
	Downloaded int64
	// Total 是预计总字节数；UnknownTotal 为 true 时该值不可信。
	Total int64
	// UnknownTotal 表示服务端没有提供总大小，界面上不应显示百分比。
	UnknownTotal bool
	// Mirror 是当前使用的下载地址，仅用于诊断与日志。
	Mirror string
}

// adaptProgress 把 app 的进度回调适配成 download 包需要的类型。
// fn 为 nil 时返回 nil，让下载引擎跳过回调。
func adaptProgress(fn func(Progress)) func(download.Progress) {
	if fn == nil {
		return nil
	}
	return func(p download.Progress) {
		fn(Progress{
			Downloaded:   p.Downloaded,
			Total:        p.Total,
			UnknownTotal: p.UnknownTotal,
			Mirror:       p.Mirror,
		})
	}
}

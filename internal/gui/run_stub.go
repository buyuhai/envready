//go:build !gui

// 本文件负责：未启用 gui 构建标签时的占位实现。
//
// 它让 `go build ./...`、`go vet ./...` 与三平台 CI 在不需要 GUI 系统库的前提下
// 仍然能编译整个仓库；真正的窗口由 scripts\build.cmd（wails build -tags gui）产出。

package gui

// run 在未启用图形界面时返回一个可识别的哨兵错误，由 Main 给出准确提示。
func run() error {
	return errGUIUnavailable
}

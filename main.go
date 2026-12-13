// 本文件负责：Wails 构建入口。
//
// 为什么需要它：Wails CLI（wails build / wails dev）构建的是项目根目录的 main 包，
// 而本项目的常规入口位于 cmd/ 下。为了让 CLI 能工作，这里提供一个极薄的转发入口，
// 真正的装配仍在 internal/gui，避免出现两套界面代码。
//
// 边界：不解析参数、不写业务逻辑；所有行为与 cmd/envready-gui 完全一致。
package main

import (
	"os"

	"github.com/buyuhai/envready/internal/gui"
)

func main() {
	os.Exit(gui.Main())
}

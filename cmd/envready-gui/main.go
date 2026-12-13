// 本文件负责：主程序（图形界面）入口。
//
// 边界：只做进程级装配——把控制权交给 internal/gui，不写业务逻辑，也不直接操作控件。
// 图形界面的 Wails 装配在 internal/gui（构建标签 gui），命令行与 CI 默认构建仍可编译。
//
// 为什么还有一个仓库根目录的 main.go：Wails CLI 只构建项目根目录的 main 包，
// 那份入口同样只调用 internal/gui，避免出现两套界面实现。
package main

import (
	"os"

	"github.com/buyuhai/envready/internal/gui"
)

func main() {
	os.Exit(gui.Main())
}

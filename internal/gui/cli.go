// Package gui 负责图形界面的启动装配。
//
// 分层：
//   - 本文件（cli.go）：参数解析、退出码与启动失败文案，不依赖 Wails，任何平台都能编译；
//   - run_gui.go（构建标签 gui）：真正的 Wails 窗口装配；
//   - run_stub.go（构建标签 !gui）：未启用图形界面时的占位实现。
//
// 为什么用构建标签：Wails 在 Linux 上需要 GTK/WebKit 开发库。默认构建保持
// "内核可在任何平台独立编译"，图形界面由 scripts\build.cmd 或 wails build 显式启用。
// 这样 CI 与命令行用户不会因为缺少 GUI 系统库而无法构建（CI 的完整 GUI 构建在后续任务补上）。
package gui

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/buyuhai/envready/internal/buildinfo"
)

const (
	// appName 是展示给用户的应用名。
	appName = "EnvReady"

	// webView2URL 是微软官方的 WebView2 运行时分发入口。
	// Wails 在 Windows 上依赖它；缺少时窗口无法创建。
	webView2URL = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
)

// errGUIUnavailable 表示本次构建没有包含图形界面（未启用 gui 构建标签）。
// 用它把"构建方式不对"与"运行时环境有问题"分开，避免给错排查建议。
var errGUIUnavailable = errors.New("本次构建没有包含图形界面")

// Main 解析命令行参数并启动图形界面，返回进程退出码。
//
// 退出码约定与命令行入口一致：0 成功；1 运行期错误；2 用法错误。
// 副作用：无参数时会创建并阻塞在一个桌面窗口上，直到用户关闭窗口。
func Main() int {
	for _, arg := range os.Args[1:] {
		switch arg {
		case "--version", "-v":
			fmt.Println(buildinfo.String(appName))
			return 0
		case "--help", "-h":
			printUsage()
			return 0
		default:
			fmt.Fprintf(os.Stderr, "未识别的参数：%s\n\n", arg)
			printUsage()
			return 2
		}
	}

	if err := run(); err != nil {
		if errors.Is(err, errGUIUnavailable) {
			fmt.Fprintln(os.Stderr, "本次构建没有包含图形界面。")
			fmt.Fprintln(os.Stderr, "请使用 scripts\\build.cmd（或 wails build）构建图形界面；命令行内核仍可正常使用。")
			return 1
		}
		fmt.Fprintln(os.Stderr, "图形界面没能启动："+err.Error())
		if runtime.GOOS == "windows" {
			fmt.Fprintln(os.Stderr)
			fmt.Fprintln(os.Stderr, "常见原因是系统缺少 WebView2 运行时。安装后重试：")
			fmt.Fprintln(os.Stderr, "  "+webView2URL)
		}
		return 1
	}
	return 0
}

// printUsage 输出主程序的用法说明。
func printUsage() {
	fmt.Printf(`%s

用法：
  envready-gui --version    显示版本信息
  envready-gui --help       显示本说明

正常使用时不需要命令行参数，双击程序图标即可。
`, appName)
}

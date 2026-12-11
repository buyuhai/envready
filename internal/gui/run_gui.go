//go:build gui

// 本文件负责：启用 gui 构建标签时，真正创建 Wails 窗口并加载前端资源。
// 边界：只做窗口与资源装配，不在这里写安装、下载等业务逻辑（由 internal/app 提供）。

package gui

import (
	"github.com/buyuhai/envready/frontend"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

// run 启动 Wails 应用，直到用户关闭窗口才返回。
//
// 失败：WebView2 不可用、窗口创建失败、前端资源无法提供。
// 副作用：创建桌面窗口；进程会阻塞在事件循环里。
func run() error {
	return wails.Run(&options.App{
		Title:     "EnvReady · 环境就绪",
		Width:     1024,
		Height:    720,
		MinWidth:  880,
		MinHeight: 600,
		// 与前端背景色一致，避免窗口首次绘制时闪白/闪黑。
		BackgroundColour: &options.RGBA{R: 246, G: 248, B: 251, A: 255},
		AssetServer: &assetserver.Options{
			Assets: frontend.Assets,
		},
	})
}

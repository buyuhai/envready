//go:build gui

// 本文件负责：启用 gui 构建标签时，真正创建 Wails 窗口、装配界面服务并加载前端资源。
// 边界：只做窗口、服务与事件桥接；安装/下载等业务逻辑仍由 internal/app 提供。

package gui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/buyuhai/envready/frontend"
	"github.com/buyuhai/envready/internal/paths"
	"github.com/buyuhai/envready/internal/ui"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// run 启动 Wails 应用，直到用户关闭窗口才返回。
//
// 失败：数据目录无法确定、界面服务初始化失败、WebView2 不可用、窗口创建失败。
// 副作用：创建桌面窗口；进程会阻塞在事件循环里。
func run() error {
	layout, err := paths.New()
	if err != nil {
		return fmt.Errorf("无法确定数据目录：%w", err)
	}

	svc, ctrl, err := ui.NewService(ui.Config{
		// 开发期入口：S5 接入云端清单前，用环境变量指定组件索引（本地路径或 https）。
		// 为空时使用内置示例清单。这个值只由桌面壳读取，前端无法自行设置。
		IndexSource:  strings.TrimSpace(os.Getenv("ENVREADY_INDEX")),
		EnvRoot:      layout.EnvRoot,
		Downloads:    layout.DownloadsDir(),
		BackupDir:    layout.BackupDir(),
		LogsDir:      layout.LogsDir(),
		SettingsPath: filepath.Join(layout.AppRoot, "settings.json"),
	})
	if err != nil {
		return fmt.Errorf("初始化界面服务失败：%w", err)
	}
	desk := &Desktop{}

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
		OnStartup: func(ctx context.Context) {
			// 事件发射器与目录选择器都依赖 Wails 的启动 context，因此只能在 OnStartup 里注入。
			ctrl.AttachEmitter(func(name string, data ...interface{}) {
				runtime.EventsEmit(ctx, name, data...)
			})
			desk.attach(ctx)
		},
		OnShutdown: func(context.Context) {
			ctrl.Shutdown()
		},
		Bind: []interface{}{svc, desk},
	})
}

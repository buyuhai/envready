//go:build gui

// 本文件负责：把 Wails 的原生目录选择器暴露给前端。
// 边界：只返回用户选中的路径，不写文件；配置生成仍由 internal/ui 与 internal/editor 完成。
//
// 为什么单独放一个服务：internal/ui 刻意不依赖 Wails 运行时，这样它可以在没有图形库的
// 环境里测试。目录选择器需要 Wails 的启动 context，因此留在桌面壳里。

package gui

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// ChooseFolderOptions 是前端传给目录选择器的参数。
type ChooseFolderOptions struct {
	// Title 是对话框标题。
	Title string `json:"title"`
	// DefaultDirectory 是打开时的默认目录；为空时使用用户主目录。
	DefaultDirectory string `json:"defaultDirectory"`
}

// Desktop 是暴露给前端的桌面能力集合。
type Desktop struct {
	mu  sync.Mutex
	ctx context.Context
}

// attach 保存 Wails 的启动 context；只能由 OnStartup 调用。
func (d *Desktop) attach(ctx context.Context) {
	d.mu.Lock()
	d.ctx = ctx
	d.mu.Unlock()
}

// ChooseFolder 打开原生目录选择器，返回用户选中的绝对路径。
//
// 用户取消时返回空字符串与 nil。
// 失败：界面尚未就绪、默认目录不可用、对话框创建失败。
func (d *Desktop) ChooseFolder(opts ChooseFolderOptions) (string, error) {
	d.mu.Lock()
	ctx := d.ctx
	d.mu.Unlock()
	if ctx == nil {
		return "", errors.New("界面尚未就绪")
	}

	defaultDir := strings.TrimSpace(opts.DefaultDirectory)
	if defaultDir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			defaultDir = home
		}
	}
	if defaultDir != "" {
		if info, err := os.Stat(defaultDir); err != nil || !info.IsDir() {
			defaultDir = ""
		}
	}

	return runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{
		Title:                strings.TrimSpace(opts.Title),
		DefaultDirectory:     defaultDir,
		CanCreateDirectories: true,
	})
}

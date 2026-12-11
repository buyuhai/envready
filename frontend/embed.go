// Package frontend 负责把界面资源编译进二进制。
//
// 边界：只提供资源文件系统，不含任何业务逻辑；资源由 internal/gui 交给 Wails 的
// AssetServer 提供。
//
// 为什么放在 frontend 包而不是 cmd 里：Go 的 embed 只能嵌入当前包目录及其子目录，
// 而界面资源位于仓库根下的 frontend/，因此需要一个位于该目录内的 Go 包来承载。
package frontend

import "embed"

// Assets 是界面资源根目录（index.html 与 assets/）。
//
// 用 all: 前缀是为了把以 . 或 _ 开头的文件也包含进来；
// 只列实际用到的路径，避免把 node_modules、构建中间产物等带进二进制。
//
//go:embed all:index.html all:assets
var Assets embed.FS

// Package assets 嵌入非前端资源：目前是内置清单快照（索引与示例组件清单）。
//
// 边界：只提供文件系统，不解析 JSON；解析与校验由 manifest 包完成，
// 选择"用哪一份清单"由 app 包负责。
//
// 为什么单独一个包：Go 的 embed 只能嵌入当前包目录及其子目录，
// 而清单位于 assets/manifests/，因此需要这个位于 assets/ 下的 Go 包来承载。
package assets

import "embed"

// Manifests 是内置清单快照（manifests/index.json 与各组件清单）。
// 用 all: 前缀把以 . 或 _ 开头的文件也包含进来。
//
//go:embed all:manifests
var Manifests embed.FS

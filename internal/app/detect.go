// 本文件负责：把 detect 的检测能力暴露给上层，避免 ui 直接依赖 detect 包。
// 边界：只做类型别名与转发；具体检测规则在 internal/detect。

package app

import (
	"context"

	"github.com/buyuhai/envready/internal/detect"
)

// DetectRequest 是组件检测请求。
type DetectRequest = detect.Request

// ComponentStatus 是组件检测结果。
type ComponentStatus = detect.Result

// VersionStatus 是单个已安装版本的状态。
type VersionStatus = detect.VersionStatus

// ComponentState 是四个组件状态。
type ComponentState = detect.State

const (
	// StateNotInstalled 表示未安装。
	StateNotInstalled = detect.StateNotInstalled
	// StateReady 表示已安装且验证通过。
	StateReady = detect.StateReady
	// StateUnverified 表示已安装但未验证，或只检测到外部命令。
	StateUnverified = detect.StateUnverified
	// StateBroken 表示安装了但不可用，或环境指向了不存在的路径。
	StateBroken = detect.StateBroken
)

// Detect 检测组件状态；规则见 internal/detect。
func Detect(ctx context.Context, req DetectRequest) (ComponentStatus, error) {
	return detect.Detect(ctx, req)
}

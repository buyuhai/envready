// 本文件负责：把下载与环境变量变更的诊断事件以稳定类型暴露给上层（ui）。
// 边界：只做类型/常量别名与转发，不产生事件、不决定日志级别。

package app

import (
	"github.com/buyuhai/envready/internal/download"
	"github.com/buyuhai/envready/internal/envvar"
)

// DownloadEvent 是一次下载诊断事件。
type DownloadEvent = download.Event

// EnvChange 是一次环境变量变更的凭据。
type EnvChange = envvar.Change

// 下载事件类型别名，避免 ui 直接依赖 download 包。
const (
	DownloadEventMirrorSelected = download.EventMirrorSelected
	DownloadEventResume         = download.EventResume
	DownloadEventAttemptStart   = download.EventAttemptStart
	DownloadEventAttemptFailed  = download.EventAttemptFailed
	DownloadEventRetry          = download.EventRetry
	DownloadEventChecksumOK     = download.EventChecksumOK
	DownloadEventChecksumFailed = download.EventChecksumFailed
	DownloadEventComplete       = download.EventComplete
	DownloadEventFailed         = download.EventFailed
)

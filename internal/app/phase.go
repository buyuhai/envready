// 本文件负责：定义面向调用方的安装阶段，供界面显示进度与失败位置。
// 边界：只做类型别名与阶段常量；具体阶段在 install.Run 与 app 的环境变量步骤里上报。

package app

import "github.com/buyuhai/envready/internal/install"

// Phase 是安装阶段。
type Phase = install.Phase

const (
	// PhasePrepare 表示正在解析清单/做安装前准备（由界面层在开始前设置）。
	PhasePrepare Phase = "prepare"
	// PhaseDownload 表示正在下载安装包。
	PhaseDownload = install.PhaseDownload
	// PhaseExtract 表示正在解压并落盘。
	PhaseExtract = install.PhaseExtract
	// PhaseVerify 表示正在执行自检与冒烟验证。
	PhaseVerify = install.PhaseVerify
	// PhaseConfigure 表示正在写入环境变量。
	PhaseConfigure Phase = "configure"
)

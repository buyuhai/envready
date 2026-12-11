// Package app 负责应用装配：按依赖顺序创建各模块、注入依赖、启动生命周期，
// 并管理退出时的关停顺序。
//
// 负责：
//   - 把 paths / manifest / download / archive / install / envvar / detect / logging
//     按正确顺序组装成可用的服务；
//   - 提供"一次部署"的编排入口（选目标 → 预检 → 安装 → 配置 → 自检 → 汇报）。
//
// 不负责：
//   - 任何具体业务规则（下载协议、解压格式、注册表写入细节都在各自包里）；
//   - 界面逻辑（界面通过 internal/ui 暴露的能力调用本包）。
//
// 依赖方向：app 依赖各能力包；各能力包不允许反向依赖 app。
//
// 当前状态：自 S1 起实现；`fetch` 与 `install` 的编排入口都在本包，界面在 S3 通过 internal/ui 调用。
package app

// Package detect 负责检测某个组件在本机的状态。
//
// 负责：
//   - 读取 <ENV_ROOT>/.active.json（只读；写入与版本切换尚未实现）；
//   - 扫描 <ENV_ROOT>/<key>/<version>/ 与 .envready-install.json；
//   - 比较用户 PATH，推断激活版本并发现指向不存在目录的残留项；
//   - 在没有自管版本时，从 PATH 识别外部安装的命令；
//   - 归入四种状态：未安装 / 已装可用 / 已装待验证 / 有问题。
//
// 不负责：
//   - 修改任何东西（只读）；不执行安装或 verify 命令；
//   - 探测"常见安装路径"（如 Program Files）——需要清单提供 detect_hints，
//     当前清单 schema 尚未包含该字段。
//
// 关键约束：半成品（缺关键命令）必须判为有问题；外部安装只标记"待验证"，
// 不能假装已验证。详见设计文档 05 的 5.7 与 13 的 detect 测试。
package detect

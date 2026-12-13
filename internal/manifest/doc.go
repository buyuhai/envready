// Package manifest 负责资源清单的解析、格式校验与搜索。
//
// 负责：
//   - 组件索引（index.json）与组件清单（<key>.json）的 JSON 解析；
//   - schema 版本闸门（过新拒绝）、字段自洽校验、按显示名/key/别名搜索；
//   - 按结构体取值，未知字段自然忽略。
//
// 不负责：
//   - 网络拉取、缓存与来源选择（由 app 编排；内置快照的原始字节由 assets 包提供）；
//   - 决定"装到哪"（install / paths）；
//   - 下载安装包（download）。
//
// 关键约束：来源不可信时（schema 过新、内容不自洽）必须拒绝，不能猜测。
package manifest

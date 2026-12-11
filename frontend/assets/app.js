// 本文件负责：界面骨架的最小前端逻辑。
//
// 目前只做一件事：标记"脚本已经执行"。
// 后续 S4 的启动健康检查需要区分"页面加载了"与"脚本真的跑起来了"，
// 这里先用一个可观察的标记把这条链路留出来。
document.documentElement.dataset.frontendReady = "true";

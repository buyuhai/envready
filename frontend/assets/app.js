// 本文件负责：界面骨架的最小前端逻辑。
//
// 目前做两件事：
//   1. 标记"脚本已经执行"，供后续健康检查区分"页面加载了"与"脚本真的跑起来了"；
//   2. 调用 Wails 绑定层读取程序版本，证明前端与 Go 服务的绑定确实生效。
document.documentElement.dataset.frontendReady = "true";

(async function showVersion() {
  const el = document.querySelector("[data-backend-version]");
  if (!el) {
    return;
  }
  if (!window.go || !window.go.ui || !window.go.ui.Service) {
    // 绑定不可用（例如直接用浏览器打开这个文件）时不要让占位文本永远停在"正在读取"。
    el.textContent = "程序版本未知";
    return;
  }

  try {
    const version = await window.go.ui.Service.Version();
    el.textContent = "程序版本 " + (version === "dev" ? "开发版" : version);
  } catch (err) {
    // 不把技术错误展示给用户，但也不能假装读取成功。
    el.textContent = "程序版本未知";
    console.warn("读取程序版本失败", err);
  }
})();

// 本文件负责：界面骨架的最小前端逻辑。
//
// 目前做三件事：
//   1. 标记"脚本已经执行"，供后续健康检查区分"页面加载了"与"脚本真的跑起来了"；
//   2. 调用 Wails 绑定层读取程序版本，证明前端与 Go 服务的绑定确实生效；
//   3. 读取组件目录并渲染成只读列表（第一版组件列表，不含安装按钮）。
document.documentElement.dataset.frontendReady = "true";

(async function showVersion() {
  const el = document.querySelector("[data-backend-version]");
  if (!el) {
    return;
  }
  if (!window.go || !window.go.ui || !window.go.ui.Service) {
    el.textContent = "程序版本未知";
    return;
  }

  try {
    const version = await window.go.ui.Service.Version();
    el.textContent = "程序版本 " + (version === "dev" ? "开发版" : version);
  } catch (err) {
    el.textContent = "程序版本未知";
    console.warn("读取程序版本失败", err);
  }
})();

(async function showCatalog() {
  const list = document.querySelector("[data-component-list]");
  const source = document.querySelector("[data-catalog-source]");
  if (!list || !source) {
    return;
  }
  if (!window.go || !window.go.ui || !window.go.ui.Service || !window.go.ui.Service.ListComponents) {
    source.textContent = "资源列表不可用";
    return;
  }

  try {
    const view = await window.go.ui.Service.ListComponents();
    const src = view.source || {};
    let note = src.description || "资源列表";
    if (src.note) {
      note += "：" + src.note;
    }
    source.textContent = note;
    source.classList.toggle("is-example", Boolean(src.isExample));

    list.replaceChildren();
    const components = view.components || [];
    if (components.length === 0) {
      const empty = document.createElement("li");
      empty.className = "component-empty";
      empty.textContent = "资源列表里暂时没有组件。";
      list.append(empty);
      return;
    }

    const statusLabels = {
      notInstalled: "未安装",
      ready: "已装好",
      unverified: "已装，待验证",
      broken: "有问题",
      unavailable: "暂不可用",
    };

    for (const component of components) {
      const item = document.createElement("li");
      item.className = "component-item";

      const head = document.createElement("div");
      head.className = "component-head";

      const name = document.createElement("div");
      name.className = "component-name";
      name.textContent = component.name || component.key || "未命名组件";
      head.append(name);

      const state = component.supported === false ? "unavailable" : component.status || "notInstalled";
      const badge = document.createElement("span");
      badge.className = "status-badge status-" + state;
      badge.textContent = statusLabels[state] || "状态未知";
      head.append(badge);
      item.append(head);

      if (component.summary) {
        const summary = document.createElement("div");
        summary.className = "component-summary";
        summary.textContent = component.summary;
        item.append(summary);
      }
      if (component.activeVersion) {
        const active = document.createElement("div");
        active.className = "component-meta";
        active.textContent = "当前版本 " + component.activeVersion;
        item.append(active);
      }
      if (component.statusNote) {
        const note = document.createElement("div");
        note.className = "component-meta component-note";
        note.textContent = component.statusNote;
        item.append(note);
      }
      list.append(item);
    }
  } catch (err) {
    source.textContent = "资源列表加载失败";
    source.classList.remove("is-example");
    console.warn("读取资源列表失败", err);
  }
})();

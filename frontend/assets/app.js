// 本文件负责：5 步引导界面的状态机、Wails 绑定调用与事件处理。
//
// 边界：不判断"装哪个版本"、不做下载/解压/环境变量；这些都在 Go 侧。
// 这里只负责：选目标 → 确认 → 排队安装 → 汇总结果 → 告诉用户下一步。
(() => {
  "use strict";

  const STATUS_LABELS = {
    notInstalled: "未安装",
    ready: "已装好",
    unverified: "已装，待验证",
    broken: "有问题",
    unavailable: "暂不可用",
  };

  const PHASE_LABELS = {
    prepare: "正在准备",
    download: "正在下载",
    extract: "正在解压",
    verify: "正在检查是否可用",
    configure: "正在设置环境变量",
  };

  const SCREEN_BY_STEP = {
    1: "goal",
    2: "confirm",
    3: "install",
    4: "result",
    5: "next",
  };

  const EVENT_PROGRESS = "envready:install:progress";
  const EVENT_PHASE = "envready:install:phase";
  const EVENT_DONE = "envready:install:done";
  const EVENT_FAILED = "envready:install:failed";
  const EVENT_CANCELLED = "envready:install:cancelled";

  const state = {
    step: 1,
    catalog: null,
    categories: [],
    selected: [],
    unknownPath: false,
    envRoot: "",
    queue: [],
    results: [],
    currentIndex: -1,
    currentKey: "",
    currentTaskId: "",
    currentPhase: "prepare",
    running: false,
    cancelRequested: false,
    lastProgress: null,
    lastActivity: 0,
    busy: false,
    editor: null,
  };

  document.documentElement.dataset.frontendReady = "true";

  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", init);
  } else {
    init();
  }

  function init() {
    window.addEventListener("error", (event) => {
      showError("界面出错了：" + (event.message || "未知错误"));
    });
    window.addEventListener("unhandledrejection", (event) => {
      showError("界面出错了：" + errorMessage(event.reason));
    });

    wireClicks();
    showVersion();
    subscribeEvents();
    loadCatalog();
    setInterval(updateProgressWait, 1000);
  }

  // ---- 入口与目录 ----

  async function showVersion() {
    const el = document.querySelector("[data-backend-version]");
    if (!el) {
      return;
    }
    if (!service()) {
      el.textContent = "程序版本未知";
      return;
    }
    try {
      const version = await service().Version();
      el.textContent = "程序版本 " + (version === "dev" ? "开发版" : version);
    } catch (err) {
      el.textContent = "程序版本未知";
      console.warn("读取程序版本失败", err);
    }
  }

  async function loadCatalog() {
    clearError();
    setSourceNote("正在读取资源列表…", false);
    const grid = document.querySelector("[data-goal-grid]");
    if (grid) {
      grid.replaceChildren(placeholder("正在读取组件列表…"));
    }

    if (!service() || !service().ListComponents) {
      setSourceNote("资源列表不可用", false);
      renderGoalError("请通过 EnvReady 程序打开本页面。");
      return;
    }

    try {
      const view = await service().ListComponents();
      state.catalog = view;
      state.categories = Array.from(view.categories || []).sort(
        (a, b) => (a.order || 0) - (b.order || 0)
      );

      if (service().Environment) {
        try {
          const env = await service().Environment();
          state.envRoot = env && env.envRoot ? env.envRoot : "";
        } catch (err) {
          state.envRoot = "";
          console.warn("读取环境位置失败", err);
        }
      }

      const source = view.source || {};
      let note = source.description || "资源列表";
      if (source.note) {
        note += "：" + source.note;
      }
      setSourceNote(note, Boolean(source.isExample));
      renderGoal();
    } catch (err) {
      setSourceNote("资源列表加载失败", false);
      showError("资源列表加载失败：" + errorMessage(err));
      renderGoalError("资源列表加载失败，请稍后重试。");
    }
  }

  function renderGoal() {
    const grid = document.querySelector("[data-goal-grid]");
    if (!grid) {
      return;
    }
    grid.replaceChildren();

    if (!state.categories.length) {
      grid.append(placeholder("资源列表里暂时没有分类。"));
      return;
    }

    const components = (state.catalog && state.catalog.components) || [];
    for (const category of state.categories) {
      const items = components.filter(
        (c) => c.category === category.key && c.supported !== false
      );
      const installed = items.filter(
        (c) => c.status === "ready" || c.status === "unverified"
      ).length;

      const card = document.createElement("button");
      card.type = "button";
      card.className = "goal-card";
      card.dataset.goal = category.key;

      const name = document.createElement("strong");
      name.textContent = category.name || category.key;
      card.append(name);

      if (category.intro) {
        const intro = document.createElement("span");
        intro.className = "goal-intro";
        intro.textContent = category.intro;
        card.append(intro);
      }

      const meta = document.createElement("span");
      meta.className = "goal-meta";
      meta.textContent =
        items.length + " 个组件" + (installed ? " · 已装 " + installed + " 个" : "");
      card.append(meta);
      grid.append(card);
    }
  }

  function renderGoalError(message) {
    const grid = document.querySelector("[data-goal-grid]");
    if (!grid) {
      return;
    }
    grid.replaceChildren(placeholder(message));
  }

  async function selectCategory(categoryKey, unknown) {
    if (state.busy) {
      return;
    }
    if (!service() || !service().GetComponent) {
      showError("组件服务不可用，请重新打开程序。");
      return;
    }

    state.busy = true;
    clearError();
    try {
      const components = (state.catalog && state.catalog.components) || [];
      const cards = components.filter(
        (c) => c.category === categoryKey && c.supported !== false
      );
      if (!cards.length) {
        showError("这个分类暂时没有可安装的组件。");
        return;
      }

      const selected = [];
      for (const card of cards) {
        const detail = await service().GetComponent(card.key);
        const version = chooseVersion(detail);
        const statusState =
          (detail.status && detail.status.state) || card.status || "notInstalled";
        selected.push({
          key: card.key,
          name: card.name || detail.name || card.key,
          summary: card.summary || detail.summary || "",
          detail,
          version,
          statusState,
          activeVersion: (detail.status && detail.status.activeVersion) || card.activeVersion || "",
          activeDir: (detail.status && detail.status.activeDir) || "",
          externalPath: (detail.status && detail.status.externalPath) || "",
          sizeBytes: version ? version.sizeBytes || 0 : 0,
          verifyCommand: version ? version.verifyCommand || "" : "",
          verifyArgs: version ? version.verifyArgs || [] : [],
          postNotes: version ? version.postNotes || [] : [],
          action: chooseAction(statusState, version),
        });
      }

      state.selected = selected;
      state.unknownPath = Boolean(unknown);
      renderConfirm();
      setStep(2);
    } catch (err) {
      showError("准备组件信息失败：" + errorMessage(err));
    } finally {
      state.busy = false;
    }
  }

  function chooseVersion(detail) {
    const versions = (detail && detail.versions) || [];
    const supported = versions.filter((v) => v.supported);
    return supported.find((v) => v.recommended) || supported[0] || null;
  }

  function chooseAction(status, version) {
    if (!version) {
      return "unavailable";
    }
    if (status === "ready" || status === "unverified") {
      return "existing";
    }
    if (status === "broken") {
      return "reinstall";
    }
    return "install";
  }

  // ---- 第 2 步：确认 ----

  function renderConfirm() {
    const list = document.querySelector("[data-confirm-list]");
    const note = document.querySelector("[data-confirm-note]");
    if (!list) {
      return;
    }
    list.replaceChildren();

    if (note) {
      note.hidden = !state.unknownPath;
      note.textContent = state.unknownPath
        ? "我们按最常见的课程需求为你选了这些。你可以返回自己挑。"
        : "";
    }

    for (const item of state.selected) {
      const li = document.createElement("li");
      li.className = "confirm-item";

      const head = document.createElement("div");
      head.className = "component-head";
      const name = document.createElement("div");
      name.className = "component-name";
      name.textContent = item.name;
      head.append(name, statusBadge(item.statusState));
      li.append(head);

      const summary = document.createElement("div");
      summary.className = "component-summary";
      if (item.version) {
        summary.textContent =
          item.version.label + " · " + formatBytes(item.sizeBytes);
      } else {
        summary.textContent = "当前系统暂不支持这个组件。";
      }
      li.append(summary);

      if (item.activeVersion) {
        const active = document.createElement("div");
        active.className = "component-meta";
        active.textContent = "当前版本 " + item.activeVersion;
        li.append(active);
      }

      const actionRow = document.createElement("div");
      actionRow.className = "confirm-action";
      const actionLabel = document.createElement("span");
      actionLabel.textContent = "处理方式：";
      actionRow.append(actionLabel);

      const options = actionOptions(item);
      if (options.length) {
        const select = document.createElement("select");
        select.dataset.confirmAction = item.key;
        select.setAttribute("aria-label", item.name + " 的处理方式");
        for (const option of options) {
          const opt = document.createElement("option");
          opt.value = option.value;
          opt.textContent = option.label;
          opt.selected = option.value === item.action;
          select.append(opt);
        }
        actionRow.append(select);
      } else {
        const text = document.createElement("span");
        text.textContent = STATUS_LABELS.unavailable;
        actionRow.append(text);
      }
      li.append(actionRow);

      if (item.statusState === "ready" || item.statusState === "unverified") {
        const hint = document.createElement("div");
        hint.className = "component-meta component-note";
        hint.textContent =
          "使用现有的不会覆盖；重新安装会删除这个版本目录后重装。";
        li.append(hint);
      } else if (item.statusState === "broken") {
        const hint = document.createElement("div");
        hint.className = "component-meta component-note";
        hint.textContent = "这个安装看起来有问题；重新安装会删除该版本目录后重装。";
        li.append(hint);
      }

      list.append(li);
    }

    const envRoot = document.querySelector("[data-env-root]");
    if (envRoot) {
      envRoot.textContent = state.envRoot || "—";
    }
    const downloadConsent = document.querySelector("[data-consent-download]");
    const envConsent = document.querySelector("[data-consent-env]");
    if (downloadConsent) {
      downloadConsent.checked = false;
    }
    if (envConsent) {
      envConsent.checked = false;
    }
    updateTotals();
  }

  function actionOptions(item) {
    if (item.action === "unavailable") {
      return [];
    }
    if (item.statusState === "ready" || item.statusState === "unverified") {
      return [
        { value: "existing", label: "使用现有的" },
        { value: "reinstall", label: "重新安装" },
      ];
    }
    if (item.statusState === "broken") {
      return [
        { value: "reinstall", label: "重新安装" },
        { value: "skip", label: "暂不处理" },
      ];
    }
    return [{ value: "install", label: "安装" }];
  }

  function onActionChange(key, value) {
    const item = state.selected.find((i) => i.key === key);
    if (!item) {
      return;
    }
    if (["install", "reinstall", "existing", "skip"].includes(value)) {
      item.action = value;
    }
    updateTotals();
  }

  function updateTotals() {
    const target = document.querySelector("[data-total-size]");
    if (!target) {
      return;
    }
    const items = state.selected.filter(
      (i) => i.action === "install" || i.action === "reinstall"
    );
    const known = items.filter((i) => i.sizeBytes > 0);
    const total = known.reduce((sum, i) => sum + i.sizeBytes, 0);

    if (!items.length) {
      target.textContent = "无需下载";
    } else if (!known.length) {
      target.textContent = "大小未知";
    } else {
      target.textContent =
        formatBytes(total) +
        (known.length < items.length ? "（部分大小未知）" : "");
    }
    updateConsent();
  }

  function updateConsent() {
    const wrap = document.querySelector("[data-consent]");
    const downloadRow = document.querySelector("[data-consent-download-row]");
    const envRow = document.querySelector("[data-consent-env-row]");
    const start = document.querySelector('[data-action="start-install"]');
    if (!wrap || !downloadRow || !envRow || !start) {
      return;
    }
    const willInstall = state.selected.some(
      (item) => item.action === "install" || item.action === "reinstall"
    );
    wrap.hidden = !willInstall;
    downloadRow.hidden = !willInstall;
    envRow.hidden = !willInstall;
    if (!willInstall) {
      start.disabled = false;
      return;
    }
    const download = document.querySelector("[data-consent-download]");
    const env = document.querySelector("[data-consent-env]");
    start.disabled = !(download && env && download.checked && env.checked);
  }

  // ---- 第 3 步：安装队列 ----

  function startInstall() {
    clearError();

    const willInstall = state.selected.some(
      (item) => item.action === "install" || item.action === "reinstall"
    );
    if (willInstall) {
      const download = document.querySelector("[data-consent-download]");
      const env = document.querySelector("[data-consent-env]");
      if (!download || !env || !download.checked || !env.checked) {
        showError("请先勾选上面的两项确认，再开始。");
        return;
      }
    }

    const results = [];
    for (const item of state.selected) {
      if (item.action === "existing") {
        results.push({ status: "existing", item });
      } else if (item.action === "skip") {
        results.push({ status: "skipped", item });
      } else if (item.action === "unavailable") {
        results.push({ status: "unavailable", item });
      }
    }
    state.results = results;
    state.queue = state.selected.filter(
      (i) => i.action === "install" || i.action === "reinstall"
    );

    if (!state.queue.length) {
      renderResult();
      setStep(4);
      return;
    }

    state.currentIndex = -1;
    state.running = true;
    setStep(3);
    startNext();
  }

  function startNext() {
    state.currentIndex += 1;
    if (state.currentIndex >= state.queue.length) {
      finishQueue();
      return;
    }

    const item = state.queue[state.currentIndex];
    state.currentKey = item.key;
    state.currentTaskId = "";
    state.currentPhase = "prepare";
    state.cancelRequested = false;
    state.lastProgress = null;
    resetProgressUI(item);

    if (!service() || !service().StartInstall) {
      recordFailure(item, "prepare", "安装服务不可用，请重新打开程序。");
      startNext();
      return;
    }

    let started;
    try {
      started = Promise.resolve(
        service().StartInstall({
          key: item.key,
          version: item.version ? item.version.version : "",
          force: item.action === "reinstall",
        })
      );
    } catch (err) {
      recordFailure(item, "prepare", errorMessage(err));
      startNext();
      return;
    }

    started
      .then((info) => {
        if (state.currentKey !== item.key) {
          return;
        }
        state.currentTaskId = (info && info.id) || "";
        if (state.cancelRequested && state.currentTaskId && service().CancelInstall) {
          Promise.resolve(service().CancelInstall(state.currentTaskId)).catch((err) => {
            showError("取消失败：" + errorMessage(err));
          });
        }
      })
      .catch((err) => {
        if (state.currentKey !== item.key) {
          return;
        }
        recordFailure(item, "prepare", errorMessage(err));
        startNext();
      });
  }

  function resetProgressUI(item) {
    state.lastActivity = Date.now();
    updateProgressWait();
    setText("[data-install-title]", "正在准备 " + item.name + "…");
    setText("[data-install-phase]", "马上开始。");
    setText("[data-progress-text]", "—");
    setText(
      "[data-queue-text]",
      "第 " + (state.currentIndex + 1) + " / " + state.queue.length + " 个组件"
    );

    const progress = document.querySelector("[data-progress]");
    const bar = document.querySelector("[data-progress-bar]");
    if (progress) {
      progress.classList.remove("is-indeterminate");
      progress.setAttribute("aria-valuenow", "0");
    }
    if (bar) {
      bar.style.width = "0%";
    }

    const cancel = document.querySelector('[data-action="cancel"]');
    if (cancel) {
      cancel.disabled = false;
      cancel.textContent = "取消";
    }
  }

  function cancelInstall() {
    if (!state.running || state.cancelRequested) {
      return;
    }
    state.cancelRequested = true;

    const cancel = document.querySelector('[data-action="cancel"]');
    if (cancel) {
      cancel.disabled = true;
      cancel.textContent = "正在取消…";
    }

    if (state.currentTaskId && service() && service().CancelInstall) {
      Promise.resolve(service().CancelInstall(state.currentTaskId)).catch((err) => {
        showError("取消失败：" + errorMessage(err));
        if (cancel) {
          cancel.disabled = false;
          cancel.textContent = "取消";
        }
      });
    }
  }

  function finishQueue() {
    state.running = false;
    state.currentKey = "";
    state.currentTaskId = "";
    state.lastActivity = 0;
    updateProgressWait();
    renderResult();
    setStep(4);
  }

  function recordFailure(item, phase, message) {
    state.results.push({ status: "failed", item, failure: { phase, message } });
  }

  function updateProgressWait() {
    const el = document.querySelector("[data-progress-wait]");
    if (!el) {
      return;
    }
    const waiting =
      state.step === 3 &&
      state.running &&
      state.lastActivity > 0 &&
      Date.now() - state.lastActivity > 15000;
    el.hidden = !waiting;
  }

  // ---- 事件 ----

  function subscribeEvents() {
    if (!window.runtime || !window.runtime.EventsOn) {
      return;
    }
    window.runtime.EventsOn(EVENT_PHASE, onPhase);
    window.runtime.EventsOn(EVENT_PROGRESS, onProgress);
    window.runtime.EventsOn(EVENT_DONE, onDone);
    window.runtime.EventsOn(EVENT_FAILED, onFailed);
    window.runtime.EventsOn(EVENT_CANCELLED, onCancelled);
  }

  function acceptsEvent(ev) {
    if (!ev) {
      return false;
    }
    if (state.currentTaskId && ev.taskId) {
      if (ev.taskId !== state.currentTaskId) {
        return false;
      }
      // done 事件带 key；即使某个事件漏了 key，只要 taskId 匹配也接受。
      return !ev.key || ev.key === state.currentKey;
    }
    if (!ev.key || ev.key !== state.currentKey) {
      return false;
    }
    if (ev.taskId && !state.currentTaskId) {
      state.currentTaskId = ev.taskId;
    }
    return true;
  }

  function onPhase(ev) {
    if (!acceptsEvent(ev)) {
      return;
    }
    state.currentPhase = ev.phase || "prepare";
    state.lastActivity = Date.now();
    updateProgressWait();
    const item = state.queue[state.currentIndex];
    setText("[data-install-title]", item ? "正在安装 " + item.name : "正在安装");
    setText(
      "[data-install-phase]",
      (PHASE_LABELS[state.currentPhase] || "正在安装") + "…"
    );

    if (state.currentPhase !== "download" && state.currentPhase !== "prepare") {
      const progress = document.querySelector("[data-progress]");
      const bar = document.querySelector("[data-progress-bar]");
      if (progress && bar) {
        progress.classList.add("is-indeterminate");
        bar.style.width = "";
        progress.removeAttribute("aria-valuenow");
      }
    }
  }

  function onProgress(ev) {
    if (!acceptsEvent(ev)) {
      return;
    }
    state.lastActivity = Date.now();
    updateProgressWait();
    const progress = document.querySelector("[data-progress]");
    const bar = document.querySelector("[data-progress-bar]");
    const text = document.querySelector("[data-progress-text]");
    if (!progress || !bar || !text) {
      return;
    }

    if (ev.unknownTotal || !ev.total || ev.total <= 0) {
      progress.classList.add("is-indeterminate");
      bar.style.width = "";
      progress.removeAttribute("aria-valuenow");
      text.textContent = "已下载 " + formatBytes(ev.downloaded) + "（总大小未知）";
      state.lastProgress = null;
      return;
    }

    progress.classList.remove("is-indeterminate");
    const percent = Math.min(100, Math.max(0, (ev.downloaded / ev.total) * 100));
    bar.style.width = percent.toFixed(1) + "%";
    progress.setAttribute("aria-valuenow", String(Math.round(percent)));

    let line =
      "已下载 " + formatBytes(ev.downloaded) + " / " + formatBytes(ev.total);
    if (ev.downloaded >= ev.total) {
      line += " · 下载完成，正在继续";
    } else {
      const now = performance.now();
      if (state.lastProgress && now > state.lastProgress.at) {
        const seconds = (now - state.lastProgress.at) / 1000;
        const bytesPerSecond =
          (ev.downloaded - state.lastProgress.downloaded) / seconds;
        if (bytesPerSecond > 0) {
          line += " · " + formatBytes(bytesPerSecond) + "/s";
          line += " · 约 " + formatDuration((ev.total - ev.downloaded) / bytesPerSecond);
        }
      }
      state.lastProgress = { at: now, downloaded: ev.downloaded };
    }
    text.textContent = line;
  }

  function onDone(ev) {
    if (!acceptsEvent(ev)) {
      return;
    }
    const item = state.queue[state.currentIndex];
    if (item) {
      state.results.push({ status: "done", item, result: ev.result || {} });
    }
    startNext();
  }

  function onFailed(ev) {
    if (!acceptsEvent(ev)) {
      return;
    }
    const item = state.queue[state.currentIndex];
    if (item) {
      state.results.push({
        status: "failed",
        item,
        failure: { phase: ev.phase || state.currentPhase, message: ev.message || "安装失败" },
      });
    }
    startNext();
  }

  function onCancelled(ev) {
    if (!acceptsEvent(ev)) {
      return;
    }
    const item = state.queue[state.currentIndex];
    if (item) {
      state.results.push({
        status: "cancelled",
        item,
        phase: ev.phase || state.currentPhase,
      });
    }
    for (let i = state.currentIndex + 1; i < state.queue.length; i += 1) {
      state.results.push({
        status: "cancelled",
        item: state.queue[i],
        phase: "prepare",
      });
    }
    finishQueue();
  }

  // ---- 第 4 步：结果 ----

  function renderResult() {
    const list = document.querySelector("[data-result-list]");
    const summary = document.querySelector("[data-result-summary]");
    const retry = document.querySelector('[data-action="retry-failed"]');
    const next = document.querySelector('[data-action="next-step"]');
    if (!list) {
      return;
    }
    list.replaceChildren();

    const counts = {
      done: 0,
      existing: 0,
      failed: 0,
      cancelled: 0,
      skipped: 0,
      unavailable: 0,
    };
    for (const result of state.results) {
      counts[result.status] = (counts[result.status] || 0) + 1;
    }
    const usable = counts.done + counts.existing;

    if (summary) {
      const parts = [];
      if (usable) {
        parts.push("可用 " + usable + " 个");
      }
      if (counts.failed) {
        parts.push("失败 " + counts.failed + " 个");
      }
      if (counts.cancelled) {
        parts.push("取消 " + counts.cancelled + " 个");
      }
      if (counts.skipped) {
        parts.push("跳过 " + counts.skipped + " 个");
      }
      if (!parts.length) {
        parts.push("这次没有可用的环境");
      }
      summary.textContent = parts.join("，") + "。";
    }

    for (const result of state.results) {
      list.append(renderResultItem(result));
    }

    if (retry) {
      retry.hidden = counts.failed === 0;
    }
    if (next) {
      next.disabled = usable === 0;
    }
  }

  function renderResultItem(result) {
    const item = result.item;
    const li = document.createElement("li");
    li.className = "result-item";

    const head = document.createElement("div");
    head.className = "result-head";
    const name = document.createElement("div");
    name.className = "result-name";
    name.textContent = item.name;
    head.append(name);

    if (result.status === "done") {
      li.classList.add("is-success");
      head.append(statusBadge("ready"));
    } else if (result.status === "existing") {
      head.append(statusBadge(item.statusState === "unverified" ? "unverified" : "ready"));
    } else if (result.status === "failed") {
      li.classList.add("is-failure");
      head.append(statusBadge("broken"));
    } else {
      head.append(statusBadge("unavailable"));
    }
    li.append(head);

    const meta = document.createElement("div");
    meta.className = "result-meta";

    if (result.status === "done") {
      const value = result.result || {};
      meta.textContent =
        "版本 " +
        (value.version || item.version?.version || "") +
        " · 自检 " +
        (value.verifyVersion || "通过") +
        " · 位置 " +
        (value.dir || "已保存");
      if (value.envChanged) {
        meta.textContent += " · 环境变量已更新（已备份）";
      }
      li.append(meta);

      const notes = (value.postNotes || []).filter(Boolean);
      if (notes.length) {
        const note = document.createElement("div");
        note.className = "result-note";
        note.textContent = notes.join("；");
        li.append(note);
      }

      if (value.verifyOutput) {
        const details = document.createElement("details");
        details.className = "verify-output";
        const summary = document.createElement("summary");
        summary.textContent = "查看自检输出";
        const pre = document.createElement("pre");
        pre.textContent = value.verifyOutput;
        details.append(summary, pre);
        li.append(details);
      }
    } else if (result.status === "existing") {
      const version = item.activeVersion || "";
      if (item.statusState === "unverified") {
        meta.textContent = version
          ? "检测到已有安装（" + version + "，未验证）；没有重复下载。"
          : "检测到系统里已有安装（版本未验证）；没有重复下载。";
      } else {
        meta.textContent =
          "使用现有的安装" + (version ? "，当前版本 " + version : "") + "。";
      }
      li.append(meta);
    } else if (result.status === "failed") {
      const failure = result.failure || {};
      meta.textContent = "发生了什么：这次安装没有完成。";
      li.append(meta);

      const phase = document.createElement("div");
      phase.className = "result-phase";
      phase.textContent =
        "卡在哪一步：" + (PHASE_LABELS[failure.phase] || "准备阶段");
      li.append(phase);

      const cause = document.createElement("div");
      cause.className = "result-note";
      cause.textContent = "可能的原因：" + failureCause(failure.phase);
      li.append(cause);

      const advice = document.createElement("div");
      advice.className = "result-note";
      advice.textContent = "你可以怎么做：" + failureAdvice(failure.phase);
      li.append(advice);

      const detail = document.createElement("details");
      detail.className = "failure-detail";
      const summary = document.createElement("summary");
      summary.textContent = "查看技术细节（给老师看）";
      const pre = document.createElement("pre");
      pre.textContent = failure.message || "（没有更多信息）";
      detail.append(summary, pre);
      li.append(detail);

      const diagnostics = document.createElement("button");
      diagnostics.type = "button";
      diagnostics.className = "button secondary result-copy";
      diagnostics.dataset.action = "open-diagnostics";
      diagnostics.textContent = "查看诊断信息";
      li.append(diagnostics);

      const settings = document.createElement("button");
      settings.type = "button";
      settings.className = "button secondary result-copy";
      settings.dataset.action = "open-settings";
      settings.textContent = "打开设置（代理）";
      li.append(settings);
    } else if (result.status === "cancelled") {
      meta.textContent =
        "已取消（" + (PHASE_LABELS[result.phase] || "安装过程中") + "）。";
      li.append(meta);
    } else if (result.status === "skipped") {
      meta.textContent = "已跳过这个组件。";
      li.append(meta);
    } else {
      meta.textContent = "当前系统暂不支持这个组件。";
      li.append(meta);
    }

    return li;
  }

  function failureCause(phase) {
    switch (phase) {
      case "download":
        return "网络不通、学校网络需要代理，或官方服务器暂时不可用。";
      case "extract":
        return "磁盘空间不足，或安全软件拦截了安装包。";
      case "verify":
        return "解压不完整，或安全软件删除了编译器文件。";
      case "configure":
        return "修改用户环境变量时被拒绝，或系统策略不允许。";
      default:
        return "程序还没有准备好安装条件。";
    }
  }

  function failureAdvice(phase) {
    switch (phase) {
      case "download":
        return "检查网络后重试；如果学校网络需要代理，请先配置代理再试。";
      case "extract":
        return "检查磁盘剩余空间，或暂时关闭会拦截文件的软件后重试。";
      case "verify":
        return "重试一次；仍然失败就查看诊断信息并发给老师。";
      case "configure":
        return "重试一次；仍然失败就查看诊断信息并发给老师。";
      default:
        return "重新打开程序后重试；如果一直失败，查看诊断信息并发给老师。";
    }
  }

  function retryFailed() {
    const failed = state.results.filter((r) => r.status === "failed");
    if (!failed.length) {
      return;
    }
    state.queue = failed.map((r) => r.item);
    state.results = state.results.filter((r) => r.status !== "failed");
    state.currentIndex = -1;
    state.running = true;
    setStep(3);
    startNext();
  }

  // ---- 第 5 步：下一步 ----

  function renderNext() {
    const list = document.querySelector("[data-next-list]");
    if (!list) {
      return;
    }
    list.replaceChildren();

    const usable = state.results.filter(
      (r) => r.status === "done" || r.status === "existing"
    );
    if (!usable.length) {
      const li = document.createElement("li");
      li.className = "next-item";
      const text = document.createElement("div");
      text.className = "component-summary";
      text.textContent = "这次没有可用的环境。请返回结果页重试。";
      li.append(text);
      list.append(li);
      hideEditor();
      return;
    }

    for (const result of usable) {
      const item = result.item;
      const li = document.createElement("li");
      li.className = "next-item";

      const head = document.createElement("div");
      head.className = "component-head";
      const name = document.createElement("div");
      name.className = "component-name";
      name.textContent = item.name;
      head.append(name, statusBadge(result.status === "done" ? "ready" : item.statusState));
      li.append(head);

      const version =
        result.status === "done"
          ? result.result?.verifyVersion || result.result?.version || item.version?.version || ""
          : item.activeVersion || "未验证";

      const intro = document.createElement("div");
      intro.className = "component-summary";
      intro.textContent =
        "打开一个新的命令行窗口，输入下面的命令" +
        (version ? "，应该能看到版本 " + version + "。" : "。");
      li.append(intro);

      const command = formatCommand(item.verifyCommand, item.verifyArgs);
      if (command) {
        const row = document.createElement("div");
        row.className = "next-command";
        const box = document.createElement("code");
        box.className = "command-box";
        box.textContent = command;
        const copy = document.createElement("button");
        copy.type = "button";
        copy.className = "copy-button";
        copy.textContent = "复制";
        copy.dataset.copy = command;
        row.append(box, copy);
        li.append(row);
      }

      if (result.status === "existing" && item.statusState === "unverified") {
        const note = document.createElement("div");
        note.className = "result-note";
        note.textContent =
          "这是之前已有的安装，没有经过我们的验证；运行上面的命令确认它能用。";
        li.append(note);
      }

      const notes = result.status === "done"
        ? result.result?.postNotes || []
        : item.postNotes || [];
      if (notes.length) {
        const ul = document.createElement("ul");
        ul.className = "next-notes";
        for (const text of notes) {
          const note = document.createElement("li");
          note.textContent = text;
          ul.append(note);
        }
        li.append(ul);
      }

      list.append(li);
    }

    renderEditor(usable);
  }

  // ---- 第 5 步：VS Code 配置 ----

  function renderEditor(usable) {
    const card = document.querySelector("[data-editor]");
    if (!card) {
      return;
    }
    const mingw = usable.find((r) => {
      if (r.item.key !== "mingw") {
        return false;
      }
      if (r.status === "done") {
        return Boolean(r.result && r.result.dir);
      }
      return Boolean(r.item.activeDir);
    });
    if (!mingw) {
      hideEditor();
      return;
    }

    const version =
      mingw.status === "done"
        ? mingw.result?.version || mingw.item.version?.version || ""
        : mingw.item.activeVersion || "";
    state.editor = { key: "mingw", version, busy: false };

    clearEditorStatus();
    setEditorBusy(false);
    card.hidden = false;
  }

  function hideEditor() {
    const card = document.querySelector("[data-editor]");
    if (card) {
      card.hidden = true;
    }
    clearEditorStatus();
    state.editor = null;
  }

  function clearEditorStatus() {
    const status = document.querySelector("[data-editor-status]");
    if (status) {
      status.hidden = true;
      status.replaceChildren();
    }
  }

  function setEditorBusy(busy) {
    for (const button of document.querySelectorAll(
      '[data-action="editor-example"], [data-action="editor-existing"]'
    )) {
      button.disabled = Boolean(busy);
    }
  }

  async function prepareEditor(createExample) {
    if (!state.editor || state.editor.busy) {
      return;
    }
    const editor = state.editor;
    const desk = desktop();
    if (!desk || !desk.ChooseFolder) {
      showError("当前界面无法打开文件夹选择窗口，请重新打开程序。");
      return;
    }
    if (!service() || !service().PrepareEditorProject) {
      showError("编辑器配置服务不可用，请重新打开程序。");
      return;
    }

    editor.busy = true;
    setEditorBusy(true);
    clearError();
    try {
      const folder = await desk.ChooseFolder({
        title: createExample
          ? "选择一个空文件夹，用来放练习项目"
          : "选择你的代码文件夹",
        defaultDirectory: "",
      });
      if (!folder) {
        return;
      }
      clearEditorStatus();
      const result = await service().PrepareEditorProject({
        key: editor.key,
        version: editor.version || "",
        folder,
        createExample,
      });
      renderEditorResult(result, createExample);
    } catch (err) {
      showError("这次没能生成 VS Code 配置：" + errorMessage(err));
    } finally {
      editor.busy = false;
      setEditorBusy(false);
    }
  }

  function renderEditorResult(result, createExample) {
    const box = document.querySelector("[data-editor-status]");
    if (!box) {
      return;
    }
    box.hidden = false;
    box.replaceChildren();

    const title = document.createElement("p");
    title.className = "editor-result-title";
    title.textContent = createExample ? "练习项目已准备好" : "配置已生成";
    box.append(title);

    const pathRow = document.createElement("div");
    pathRow.className = "next-command";
    const boxed = document.createElement("code");
    boxed.className = "command-box";
    boxed.textContent = result.folder || "";
    const copy = document.createElement("button");
    copy.type = "button";
    copy.className = "copy-button";
    copy.textContent = "复制路径";
    copy.dataset.copy = result.folder || "";
    pathRow.append(boxed, copy);
    box.append(pathRow);

    const hint = document.createElement("p");
    hint.className = "editor-result-hint";
    hint.textContent = createExample
      ? "在 VS Code 里选择“文件 → 打开文件夹”，打开上面的文件夹；打开 hello.c 或 hello.cpp，按 Ctrl+Shift+B 编译，按 F5 运行/调试。"
      : "在 VS Code 里选择“文件 → 打开文件夹”，打开上面的文件夹；打开你的源代码文件，按 Ctrl+Shift+B 编译，按 F5 运行/调试。";
    box.append(hint);

    const extension = document.createElement("p");
    extension.className = "editor-result-note";
    extension.textContent =
      "调试和代码提示需要 VS Code 的 C/C++ 扩展（ms-vscode.cpptools）；编译本身不需要它。";
    box.append(extension);

    if (result.backups && result.backups.length) {
      const backup = document.createElement("p");
      backup.className = "editor-result-note";
      backup.textContent =
        "已备份 " +
        result.backups.length +
        " 个原有文件（同名文件的 .bak 备份），原内容没有被覆盖。";
      box.append(backup);
    }

    if (result.warnings && result.warnings.length) {
      const ul = document.createElement("ul");
      ul.className = "editor-warnings";
      for (const text of result.warnings) {
        const li = document.createElement("li");
        li.textContent = text;
        ul.append(li);
      }
      box.append(ul);
    }
  }

  // ---- 我做过什么 / 诊断 ----

  async function openHistory() {
    const dialog = document.querySelector("[data-history-dialog]");
    const list = document.querySelector("[data-history-list]");
    const empty = document.querySelector("[data-history-empty]");
    if (!dialog || !list || !empty) {
      return;
    }
    if (!service() || !service().History) {
      showError("操作记录服务不可用，请重新打开程序。");
      return;
    }

    list.replaceChildren();
    empty.hidden = true;
    empty.textContent = "还没有记录。";
    try {
      const entries = await service().History();
      if (!entries || !entries.length) {
        empty.hidden = false;
      } else {
        for (const entry of entries) {
          const li = document.createElement("li");
          li.className = "history-item";
          const at = document.createElement("span");
          at.className = "history-at";
          at.textContent = entry.at || "";
          const text = document.createElement("span");
          text.className = "history-text";
          text.textContent = entry.text || "";
          li.append(at, text);
          list.append(li);
        }
      }
    } catch (err) {
      empty.hidden = false;
      empty.textContent = "读取操作记录失败：" + errorMessage(err);
    }

    if (typeof dialog.showModal === "function") {
      if (!dialog.open) {
        dialog.showModal();
      }
    } else {
      dialog.setAttribute("open", "");
    }
  }

  function closeHistory() {
    const dialog = document.querySelector("[data-history-dialog]");
    if (!dialog) {
      return;
    }
    if (typeof dialog.close === "function" && dialog.open) {
      dialog.close();
    } else {
      dialog.removeAttribute("open");
    }
  }

  async function openDiagnostics() {
    const dialog = document.querySelector("[data-diagnostics-dialog]");
    const pre = document.querySelector("[data-diagnostics-text]");
    const status = document.querySelector("[data-diagnostics-status]");
    if (!dialog || !pre) {
      return;
    }
    if (!service() || !service().Diagnostics) {
      showError("诊断信息服务不可用，请重新打开程序。");
      return;
    }
    if (status) {
      status.hidden = true;
      status.classList.remove("is-error");
    }
    pre.textContent = "";
    try {
      const text = await service().Diagnostics();
      pre.textContent = text;
    } catch (err) {
      if (status) {
        status.textContent = "生成诊断信息失败：" + errorMessage(err);
        status.classList.add("is-error");
        status.hidden = false;
      }
    }
    if (typeof dialog.showModal === "function") {
      if (!dialog.open) {
        dialog.showModal();
      }
    } else {
      dialog.setAttribute("open", "");
    }
  }

  function closeDiagnostics() {
    const dialog = document.querySelector("[data-diagnostics-dialog]");
    if (!dialog) {
      return;
    }
    if (typeof dialog.close === "function" && dialog.open) {
      dialog.close();
    } else {
      dialog.removeAttribute("open");
    }
  }

  async function copyDiagnosticsText(button) {
    const pre = document.querySelector("[data-diagnostics-text]");
    const status = document.querySelector("[data-diagnostics-status]");
    if (!pre || !pre.textContent) {
      return;
    }
    await copyText(pre.textContent, button);
    if (status) {
      status.textContent = "已复制诊断信息。";
      status.classList.remove("is-error");
      status.hidden = false;
    }
  }

  function setHelpStatus(text, isError) {
    const el = document.querySelector("[data-help-status]");
    if (!el) {
      return;
    }
    if (!text) {
      el.hidden = true;
      el.textContent = "";
      el.classList.remove("is-error");
      return;
    }
    el.textContent = text;
    el.hidden = false;
    el.classList.toggle("is-error", Boolean(isError));
  }

  function setHelpOutput(text) {
    const el = document.querySelector("[data-help-output]");
    if (!el) {
      return;
    }
    if (!text) {
      el.hidden = true;
      el.textContent = "";
      return;
    }
    el.textContent = text;
    el.hidden = false;
  }

  async function helpVerify() {
    if (!service() || !service().VerifyInstall) {
      setHelpStatus("重新验证服务不可用，请重新打开程序。", true);
      return;
    }
    setHelpOutput("");
    setHelpStatus("正在重新验证 C/C++ 安装…", false);
    try {
      const res = await service().VerifyInstall("mingw", "");
      let text = "自检通过";
      if (res.verifyVersion) {
        text += "（版本 " + res.verifyVersion + "）";
      }
      if (res.smokeChecked) {
        text += "；冒烟验证通过";
      }
      setHelpStatus(text + "。", false);
      setHelpOutput(res.output || "");
    } catch (err) {
      setHelpStatus(
        "重新验证没有通过。可能是编译器文件被杀毒软件删除，或安装不完整。",
        true
      );
      setHelpOutput("技术细节：\n" + errorMessage(err));
    }
  }

  async function helpEditor() {
    const desk = desktop();
    if (!desk || !desk.ChooseFolder) {
      setHelpStatus("当前界面无法打开文件夹选择窗口。", true);
      return;
    }
    if (!service() || !service().PrepareEditorProject) {
      setHelpStatus("编辑器配置服务不可用，请重新打开程序。", true);
      return;
    }
    const folder = await desk.ChooseFolder({
      title: "选择你的代码文件夹",
      defaultDirectory: "",
    });
    if (!folder) {
      return;
    }
    setHelpOutput("");
    setHelpStatus("正在生成 VS Code 配置…", false);
    try {
      const res = await service().PrepareEditorProject({
        key: "mingw",
        version: "",
        folder,
        createExample: false,
      });
      setHelpStatus(
        "配置已生成：" +
          res.folder +
          "。在 VS Code 里打开这个文件夹，按 Ctrl+Shift+B 编译，按 F5 运行/调试。",
        false
      );
      if (res.warnings && res.warnings.length) {
        setHelpOutput(res.warnings.join("\n"));
      }
    } catch (err) {
      setHelpStatus(
        "这次没能生成 VS Code 配置。请确认 C/C++ 已经安装好，然后再试一次。",
        true
      );
      setHelpOutput("技术细节：\n" + errorMessage(err));
    }
  }

  function openHelp() {
    const dialog = document.querySelector("[data-help-dialog]");
    if (!dialog) {
      return;
    }
    setHelpStatus("", false);
    setHelpOutput("");
    if (typeof dialog.showModal === "function") {
      if (!dialog.open) {
        dialog.showModal();
      }
    } else {
      dialog.setAttribute("open", "");
    }
  }

  function closeHelp() {
    const dialog = document.querySelector("[data-help-dialog]");
    if (!dialog) {
      return;
    }
    if (typeof dialog.close === "function" && dialog.open) {
      dialog.close();
    } else {
      dialog.removeAttribute("open");
    }
  }

  // ---- 设置 ----

  async function openSettings() {
    const dialog = document.querySelector("[data-settings-dialog]");
    if (!dialog) {
      return;
    }
    if (!service() || !service().Settings) {
      showError("设置服务不可用，请重新打开程序。");
      return;
    }
    setSettingsStatus("", false);
    if (typeof dialog.showModal === "function") {
      if (!dialog.open) {
        dialog.showModal();
      }
    } else {
      dialog.setAttribute("open", "");
    }
    await refreshSettings();
  }

  function closeSettings() {
    const dialog = document.querySelector("[data-settings-dialog]");
    if (!dialog) {
      return;
    }
    if (typeof dialog.close === "function" && dialog.open) {
      dialog.close();
    } else {
      dialog.removeAttribute("open");
    }
  }

  async function refreshSettings() {
    try {
      const view = await service().Settings();
      const proxy = document.querySelector("[data-settings-proxy]");
      const envRoot = document.querySelector("[data-settings-env-root]");
      if (proxy) {
        proxy.value = view.proxyUrl || "";
      }
      if (envRoot) {
        envRoot.textContent = view.envRoot || "—";
      }
    } catch (err) {
      setSettingsStatus("读取设置失败：" + errorMessage(err), true);
      return;
    }
    await Promise.all([refreshBackups(), refreshVersions()]);
  }

  async function refreshBackups() {
    const list = document.querySelector("[data-backups-list]");
    const empty = document.querySelector("[data-backups-empty]");
    if (!list || !empty) {
      return;
    }
    try {
      const items = await service().Backups();
      list.replaceChildren();
      empty.hidden = items.length > 0;
      for (const item of items) {
        const li = document.createElement("li");
        li.className = "settings-item";

        const main = document.createElement("div");
        main.className = "settings-item-main";
        const title = document.createElement("div");
        title.className = "settings-item-title";
        title.textContent = item.component + " 的备份";
        const meta = document.createElement("div");
        meta.className = "settings-item-meta";
        meta.textContent = item.createdAt + " · " + item.name;
        main.append(title, meta);

        const button = document.createElement("button");
        button.type = "button";
        button.className = "button secondary settings-action";
        button.dataset.action = "restore-backup";
        button.dataset.backup = item.name;
        button.textContent = "还原";
        button.setAttribute("aria-label", "还原 " + item.component + " 的备份");

        li.append(main, button);
        list.append(li);
      }
    } catch (err) {
      setSettingsStatus("读取备份失败：" + errorMessage(err), true);
    }
  }

  async function refreshVersions() {
    const list = document.querySelector("[data-versions-list]");
    const empty = document.querySelector("[data-versions-empty]");
    if (!list || !empty) {
      return;
    }
    try {
      const items = await service().Versions();
      list.replaceChildren();
      empty.hidden = items.length > 0;
      for (const item of items) {
        const li = document.createElement("li");
        li.className = "settings-item";

        const main = document.createElement("div");
        main.className = "settings-item-main";
        const title = document.createElement("div");
        title.className = "settings-item-title";
        title.textContent = item.key + " " + item.version;
        if (item.active) {
          const badge = document.createElement("span");
          badge.className = "settings-badge";
          badge.textContent = "当前使用";
          title.append(" ", badge);
        }
        const meta = document.createElement("div");
        meta.className = "settings-item-meta";
        meta.textContent =
          formatBytes(item.sizeBytes) +
          (item.installedAt ? " · 安装于 " + item.installedAt : "") +
          (item.verified ? "" : " · 未验证");
        main.append(title, meta);

        const button = document.createElement("button");
        button.type = "button";
        button.className = "button secondary settings-action settings-danger";
        button.dataset.action = "remove-version";
        button.dataset.key = item.key;
        button.dataset.version = item.version;
        button.textContent = "删除";
        button.setAttribute(
          "aria-label",
          "删除 " + item.key + " " + item.version + "（不可恢复）"
        );
        button.disabled = Boolean(item.active);

        li.append(main, button);
        list.append(li);
      }
    } catch (err) {
      setSettingsStatus("读取已安装版本失败：" + errorMessage(err), true);
    }
  }

  async function saveSettings() {
    const input = document.querySelector("[data-settings-proxy]");
    if (!input) {
      return;
    }
    try {
      const view = await service().SaveSettings({ proxyUrl: input.value });
      input.value = view.proxyUrl || "";
      setSettingsStatus(
        view.proxyUrl ? "代理设置已保存。" : "已改为使用系统代理设置。",
        false
      );
    } catch (err) {
      setSettingsStatus("保存代理失败：" + errorMessage(err), true);
    }
  }

  async function restoreBackup(name) {
    if (!name) {
      return;
    }
    const ok = window.confirm(
      "还原会把这台电脑的用户环境变量恢复到这次安装之前的快照。继续吗？"
    );
    if (!ok) {
      return;
    }
    try {
      await service().RestoreBackup(name);
      setSettingsStatus(
        "已还原环境变量。请重新打开命令行窗口；EnvReady 重启后完全生效。",
        false
      );
      await refreshBackups();
    } catch (err) {
      setSettingsStatus("还原备份失败：" + errorMessage(err), true);
    }
  }

  async function removeVersion(key, version) {
    if (!key || !version) {
      return;
    }
    const ok = window.confirm(
      "删除 " + key + " " + version + "？删除后不可恢复。"
    );
    if (!ok) {
      return;
    }
    try {
      await service().RemoveVersion(key, version);
      setSettingsStatus("已删除 " + key + " " + version + "。", false);
      await refreshVersions();
    } catch (err) {
      setSettingsStatus("删除版本失败：" + errorMessage(err), true);
    }
  }

  function setSettingsStatus(text, isError) {
    const el = document.querySelector("[data-settings-status]");
    if (!el) {
      return;
    }
    if (!text) {
      el.hidden = true;
      el.textContent = "";
      el.classList.remove("is-error");
      return;
    }
    el.textContent = text;
    el.hidden = false;
    el.classList.toggle("is-error", Boolean(isError));
  }

  // ---- 操作与工具 ----

  function wireClicks() {
    document.addEventListener("click", async (event) => {
      const copy = event.target.closest("[data-copy]");
      if (copy) {
        await copyText(copy.dataset.copy, copy);
        return;
      }

      const goal = event.target.closest("[data-goal]");
      if (goal) {
        await selectCategory(goal.dataset.goal, false);
        return;
      }

      const action = event.target.closest("[data-action]");
      if (!action) {
        return;
      }

      switch (action.dataset.action) {
        case "unknown": {
          const first = state.categories[0];
          if (!first) {
            showError("资源列表里还没有可推荐的内容。");
            return;
          }
          await selectCategory(first.key, true);
          break;
        }
        case "back-goal":
          state.selected = [];
          state.queue = [];
          state.results = [];
          state.editor = null;
          setStep(1);
          await loadCatalog();
          break;
        case "start-install":
          startInstall();
          break;
        case "cancel":
          cancelInstall();
          break;
        case "retry-failed":
          retryFailed();
          break;
        case "next-step":
          renderNext();
          setStep(5);
          break;
        case "editor-example":
          await prepareEditor(true);
          break;
        case "editor-existing":
          await prepareEditor(false);
          break;
        case "open-history":
          await openHistory();
          break;
        case "close-history":
          closeHistory();
          break;
        case "open-diagnostics":
          await openDiagnostics();
          break;
        case "close-diagnostics":
          closeDiagnostics();
          break;
        case "copy-diagnostics-text":
          await copyDiagnosticsText(action);
          break;
        case "help-verify":
          await helpVerify();
          break;
        case "help-editor":
          await helpEditor();
          break;
        case "help-settings":
          closeHelp();
          await openSettings();
          break;
        case "open-help":
          openHelp();
          break;
        case "close-help":
          closeHelp();
          break;
        case "help-history":
          closeHelp();
          await openHistory();
          break;
        case "open-settings":
          await openSettings();
          break;
        case "close-settings":
          closeSettings();
          break;
        case "save-settings":
          await saveSettings();
          break;
        case "restore-backup":
          await restoreBackup(action.dataset.backup);
          break;
        case "remove-version":
          await removeVersion(action.dataset.key, action.dataset.version);
          break;
        case "finish":
          state.selected = [];
          state.queue = [];
          state.results = [];
          state.editor = null;
          setStep(1);
          await loadCatalog();
          break;
        default:
          break;
      }
    });

    document.addEventListener("change", (event) => {
      if (
        event.target.matches("[data-consent-download], [data-consent-env]")
      ) {
        updateConsent();
        return;
      }
      const select = event.target.closest("[data-confirm-action]");
      if (!select) {
        return;
      }
      onActionChange(select.dataset.confirmAction, select.value);
    });
  }

  function setStep(step) {
    state.step = step;
    for (const screen of document.querySelectorAll("[data-screen]")) {
      screen.hidden = screen.dataset.screen !== SCREEN_BY_STEP[step];
    }
    const wizard = document.querySelector(".wizard");
    if (wizard) {
      if (step === 3) {
        wizard.setAttribute("aria-busy", "true");
      } else {
        wizard.removeAttribute("aria-busy");
      }
    }
    if (step !== 3) {
      const wait = document.querySelector("[data-progress-wait]");
      if (wait) {
        wait.hidden = true;
      }
    }
    const current = document.querySelector(
      '[data-screen="' + SCREEN_BY_STEP[step] + '"]'
    );
    const heading = current ? current.querySelector("h2") : null;
    if (heading) {
      if (!heading.hasAttribute("tabindex")) {
        heading.setAttribute("tabindex", "-1");
      }
      heading.focus({ preventScroll: true });
    }
    for (const dot of document.querySelectorAll("[data-step-dot]")) {
      const n = Number(dot.dataset.stepDot);
      dot.classList.toggle("is-current", n === step);
      dot.classList.toggle("is-done", n < step);
      if (n === step) {
        dot.setAttribute("aria-current", "step");
      } else {
        dot.removeAttribute("aria-current");
      }
    }
    clearError();
    window.scrollTo({ top: 0, behavior: "auto" });
  }

  function setSourceNote(text, isExample) {
    const el = document.querySelector("[data-catalog-source]");
    if (!el) {
      return;
    }
    el.textContent = text;
    el.classList.toggle("is-example", Boolean(isExample));
  }

  function showError(message) {
    const el = document.querySelector("[data-wizard-error]");
    if (!el) {
      return;
    }
    el.textContent = message;
    el.hidden = false;
  }

  function clearError() {
    const el = document.querySelector("[data-wizard-error]");
    if (!el) {
      return;
    }
    el.hidden = true;
    el.textContent = "";
  }

  function setText(selector, text) {
    const el = document.querySelector(selector);
    if (el) {
      el.textContent = text;
    }
  }

  function placeholder(text) {
    const p = document.createElement("p");
    p.className = "placeholder";
    p.textContent = text;
    return p;
  }

  function statusBadge(stateName) {
    const span = document.createElement("span");
    span.className = "status-badge status-" + stateName;
    span.textContent = STATUS_LABELS[stateName] || "状态未知";
    return span;
  }

  function formatCommand(command, args) {
    if (!command) {
      return "";
    }
    return [command, ...(args || [])]
      .map((part) => (/\s/.test(part) ? JSON.stringify(part) : part))
      .join(" ");
  }

  function formatBytes(bytes) {
    const n = Number(bytes) || 0;
    if (n <= 0) {
      return "大小未知";
    }
    const units = ["B", "KB", "MB", "GB"];
    let value = n;
    let index = 0;
    while (value >= 1024 && index < units.length - 1) {
      value /= 1024;
      index += 1;
    }
    const digits = index === 0 || value >= 10 ? 0 : 1;
    return value.toFixed(digits) + " " + units[index];
  }

  function formatDuration(seconds) {
    const s = Math.max(1, Math.round(seconds));
    if (s < 60) {
      return s + " 秒";
    }
    const minutes = Math.floor(s / 60);
    const rest = s % 60;
    return minutes + " 分" + (rest ? " " + rest + " 秒" : "");
  }

  function errorMessage(err) {
    if (!err) {
      return "未知错误";
    }
    return err.message || String(err);
  }

  async function copyText(text, button) {
    if (!text) {
      return;
    }
    let ok = false;
    try {
      await navigator.clipboard.writeText(text);
      ok = true;
    } catch (err) {
      ok = fallbackCopy(text);
    }
    const original = button.textContent;
    button.textContent = ok ? "已复制" : "复制失败";
    setTimeout(() => {
      button.textContent = original;
    }, 1500);
  }

  function fallbackCopy(text) {
    const area = document.createElement("textarea");
    area.value = text;
    area.style.position = "fixed";
    area.style.opacity = "0";
    document.body.append(area);
    area.select();
    let ok = false;
    try {
      ok = document.execCommand("copy");
    } catch (err) {
      ok = false;
    }
    area.remove();
    return ok;
  }

  function service() {
    if (!window.go || !window.go.ui || !window.go.ui.Service) {
      return null;
    }
    return window.go.ui.Service;
  }

  function desktop() {
    if (!window.go || !window.go.gui || !window.go.gui.Desktop) {
      return null;
    }
    return window.go.gui.Desktop;
  }
})();

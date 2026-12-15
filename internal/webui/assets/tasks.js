"use strict";

function taskLink(label, href) {
  const link = el("a", label, "text-link");
  link.href = href;
  return link;
}

function renderTaskStatus() {
  const bar = select("#task-status");
  const task = activeTask;
  bar.hidden = !task;
  bar.replaceChildren();
  if (!task) return;
  const info = el("div");
  const mode = task.range ? "历史补采" : "增量采集";
  info.append(el("strong", [task.account, task.name, mode].join(" / ")));
  const detail = el("p", task.message);
  detail.setAttribute("role", "status");
  info.append(detail);
  const actions = el("div", undefined, "task-actions");
  if (task.controller) {
    const cancel = button("取消任务", () => {
      cancel.disabled = true;
      task.controller?.abort();
    }, "quiet");
    actions.append(cancel);
  } else {
    if (task.denied) actions.append(taskLink("检查账号凭证", "#accounts/edit/" + encodeURIComponent(task.account)));
    if (task.retry) actions.append(taskLink("重新检查", task.page));
    if (task.samples) actions.append(taskLink("查看收发记录", "#outputs?view=deliveries"));
    actions.append(taskLink("返回产品覆盖", task.back), button("收起结果", () => {
      activeTask = null;
      renderTaskStatus();
    }, "quiet"));
  }
  bar.append(info, actions);
}

function describeTask(task, result) {
  task.samples = result.Samples;
  if (task.range) {
    task.retry = !!result.Failures;
    const status = result.Failures ? "补采有错误" : "补采完成";
    return status + "。匹配 " + result.Targets + " 个指标目标，完成 " + result.CompletedWindows +
      " 个窗口，其中 " + result.EmptyWindows + " 个为空。读取 " + result.Samples + " 个样本。" + (result.FirstError || "");
  }
  if (result.RunErrors) {
    const issue = result.Issue;
    task.retry = true;
    task.denied = issue?.Class === "denied";
    const detail = [issue?.Action, issue?.Scope, issue?.Metric, issue?.HTTP && "HTTP " + issue.HTTP,
      issue?.Code, issue?.RequestID && "请求 ID " + issue.RequestID].filter(Boolean);
    return "采集出现 " + result.RunErrors + " 个错误，读取 " + result.Samples + " 个样本。" +
      (detail.join(" · ") || "请查看采集器日志。");
  }
  if (!result.Targets) return "云端没有返回与当前产品策略匹配的指标。";
  if (!result.QueriedTargets) return "增量窗口已追平，本次无需重复查询。";
  return "增量采集完成。已查询 " + result.QueriedTargets + " 个指标目标，读取 " + result.Samples + " 个样本。";
}

function updateTaskControls() {
  for (const control of panel.querySelectorAll("[data-task-control]")) control.disabled = !!activeTask?.controller;
}

async function startProductTask(account, scope, range, filters) {
  if (activeTask?.controller) return;
  if (pendingSave) { note("配置正在保存，保存完成后可以采集。"); return; }
  const controller = new AbortController();
  const task = {
    account: account.ID, name: state.Catalogs[account.Provider].Products[scope].Name, scope, range, controller,
    page: taskURL(account.ID, scope, range ? "history" : "current", filters),
    back: coverageURL(account.ID, filters),
    message: "正在查询云端。可在此标签页切换栏目，刷新或关闭会中断任务。",
  };
  activeTask = task;
  renderTaskStatus();
  select("#task-status").scrollIntoView({block: "nearest"});
  updateTaskControls();
  try {
    const result = await request({Account: account.ID, Product: scope, ...range},
      range ? "/api/backfill" : "/api/collect-product", controller.signal);
    if (activeTask === task) task.message = describeTask(task, result);
  } catch (e) {
    if (activeTask !== task) return;
    task.retry = true;
    task.message = controller.signal.aborted ? "已取消请求。已落盘的指标页会保留。" : e.message;
  } finally {
    if (activeTask === task) {
      task.controller = null;
      renderTaskStatus();
      updateTaskControls();
      if (!range) panel.querySelector(".coverage-body")?.dispatchEvent(new CustomEvent("collection-finished", {detail: account.ID}));
    }
  }
}

function renderProductTask(account, scope, params) {
  const historyMode = params.get("mode") === "history";
  const catalog = state.Catalogs[account.Provider];
  const box = el("form", undefined, "product-collection");
  const run = el("button", historyMode ? "开始补采" : "立即采集", "primary");
  run.dataset.taskControl = "";
  const actions = el("div", undefined, "task-actions");
  actions.append(run);
  let readRange;
  if (historyMode) {
    if (!catalog.HistoryRetentionDays) {
      panel.append(el("p", "当前厂商尚未启用历史补采。"));
      return;
    }
    const days = Math.min(catalog.HistoryRetentionDays, state.Config.Storage.SampleDays);
    const localTime = ms => {
      const date = new Date(ms);
      return new Date(ms - date.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
    };
    const earliest = now => Math.ceil((now - days * 86400000) / 60000) * 60000;
    const previous = activeTask?.account === account.ID && activeTask.scope === scope ? activeTask.range : null;
    const area = el("div", undefined, "fields");
    const presets = el("div", undefined, "presets");
    const from = field(area, "HistoryFrom", "开始时间（含）", "", {type:"datetime-local", required:true});
    const to = field(area, "HistoryTo", "结束时间（不含）", "", {type:"datetime-local", required:true});
    function preset(hours) {
      const now = Date.now();
      from.value = localTime(Math.max(earliest(now), now - hours * 3600000));
      to.value = localTime(now);
      from.setCustomValidity("");
      to.setCustomValidity("");
    }
    preset(1);
    if (previous) {
      from.value = localTime(Date.parse(previous.From));
      to.value = localTime(Date.parse(previous.To));
    }
    from.min = localTime(earliest(Date.now()));
    for (const [label, hours] of [["近 1 小时", 1], ["近 24 小时", 24], ["近 7 天", 168]]) {
      if (hours <= days * 24) {
        const buttonPreset = button(label, () => preset(hours), "quiet");
        buttonPreset.dataset.taskControl = "";
        presets.append(buttonPreset);
      }
    }
    from.dataset.taskControl = to.dataset.taskControl = "";
    box.oninput = () => { from.setCustomValidity(""); to.setCustomValidity(""); };
    readRange = () => {
      const start = Date.parse(from.value), end = Date.parse(to.value);
      const now = Date.now();
      if (start < earliest(now)) from.setCustomValidity("开始时间已超出可补采范围。");
      if (end <= start || end > now) to.setCustomValidity("结束时间须晚于开始时间，且不能晚于当前时间。");
      if (!box.reportValidity()) return null;
      return {From: new Date(start).toISOString(), To: new Date(end).toISOString()};
    };
    box.append(el("p", "时区 " + Intl.DateTimeFormat().resolvedOptions().timeZone + "。厂商可查 " +
      catalog.HistoryRetentionDays + " 天，本地保留 " + state.Config.Storage.SampleDays + " 天，可补采最近 " + days + " 天。", "help"), area, presets);
  } else {
    box.append(el("p", "使用当前产品策略发现指标，并查询尚未完成的窗口。", "help"));
  }
  box.append(actions);
  box.onsubmit = event => {
    event.preventDefault();
    const range = historyMode ? readRange() : null;
    if (!historyMode || range) startProductTask(account, scope, range, params);
  };
  panel.append(box);
  updateTaskControls();
}

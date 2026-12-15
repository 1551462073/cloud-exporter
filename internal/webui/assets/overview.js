"use strict";

function durationText(ns) {
  if (ns < 1000) return ns + " ns";
  if (ns < 1e6)
    return (
      (ns / 1000).toLocaleString("zh-CN", { maximumFractionDigits: 2 }) + " µs"
    );
  return (
    (ns / 1e6).toLocaleString("zh-CN", { maximumFractionDigits: 2 }) + " ms"
  );
}

function byteText(bytes) {
  if (bytes < 1024) return bytes + " B";
  const mib = bytes >= 1024 * 1024;
  return (
    (bytes / (mib ? 1024 * 1024 : 1024)).toLocaleString("zh-CN", {
      maximumFractionDigits: 1,
    }) + (mib ? " MiB" : " KiB")
  );
}

function comparisonBar(value, maximum) {
  const bar = el("meter");
  bar.min = 0;
  bar.max = Math.max(1, maximum);
  bar.value = value;
  // Each bar has a visible, formatted equivalent next to it.
  bar.setAttribute("aria-hidden", "true");
  return bar;
}
function reading(list, name, value) {
  const pair = el("div");
  pair.append(el("dt", name), el("dd", value));
  list.append(pair);
}
function collectionStatus(data) {
  const run = el("section", undefined, "run-state");
  let cycle = "等待首次采集";
  if (!data.AccountCount) cycle = "等待配置账号";
  else if (data.Collecting) cycle = "采集中";
  else if (data.RunErrors) cycle = "最近一轮有错误";
  else if (data.LastRun && !data.Targets) cycle = "未发现匹配的指标";
  else if (data.LastRun && !data.QueriedTargets) cycle = "已追平当前采集窗口";
  else if (data.LastRun && !data.Samples) cycle = "本轮未读取到样本";
  else if (data.LastRun) cycle = "已采到样本";
  run.dataset.tone = !data.AccountCount ? "setup" : data.RunErrors ? "issue" : data.Samples ? "samples" : "pending";
  const status = el("div", undefined, "cycle");
  status.append(el("h3", "采集状态"), el("strong", cycle));
  run.append(status);
  const action = el("a", "", "link-action");
  if (!data.AccountCount) {
    run.append(el("p", "填入百度云 Access Key 和 Secret Key 后，采集器会按账号权限发现资源和指标。", "sub"));
    action.textContent = "添加云账号";
    action.href = "#accounts/new";
  } else {
    const facts = el("dl", undefined, "run-facts");
    if (data.LastRun) {
      reading(facts, "上轮目标", data.Targets);
      reading(facts, "上轮解析样本", data.Samples);
      reading(facts, "上轮错误", data.RunErrors);
    }
    reading(facts, "当前配置最近成功", data.LastSuccess
      ? new Date(data.LastSuccess * 1000).toLocaleString("zh-CN", {hour12: false})
      : "暂无记录");
    run.append(facts);
    const issue = data.Issue;
    if (issue) {
      const step = { recovery: "归档恢复", discovery: "指标发现", fetch: "指标采集" }[issue.Stage];
      const where = [issue.Account, issue.Region, issue.Scope, issue.Metric].filter(Boolean).join(" / ");
      run.append(el("p", "上轮首个错误出现在" + step + (where ? "（" + where + "）" : "") +
        (issue.Class === "denied" ? "。云端拒绝访问，请核对凭证和只读权限。" : "。可在采集器日志中查看原因。"), "run-issue"));
    }
    if (issue?.Account && issue.Scope && issue.Class !== "denied") {
      action.textContent = "检查产品 " + issue.Scope;
      action.href = coverageURL(issue.Account) + "&q=" + encodeURIComponent(issue.Scope);
    } else if (issue?.Account) {
      action.textContent = "检查账号 " + issue.Account;
      action.href = "#accounts/edit/" + encodeURIComponent(issue.Account);
    } else if (data.RunErrors || !data.LastRun || !data.Targets || (data.QueriedTargets && !data.Samples)) {
      action.textContent = "检查产品覆盖";
      action.href = "#coverage";
    } else {
      action.textContent = "接入 Prometheus";
      action.href = "#outputs";
    }
  }
  const actions = el("div", undefined, "run-actions");
  actions.append(action);
  const coverage = el("a", data.AccountCount ? "查看产品覆盖" : "浏览支持的产品", "text-link");
  coverage.href = coverageURL(data.Issue?.Account);
  if (action.hash !== coverage.hash) actions.append(coverage);
  run.append(actions);
  return run;
}
function pageTimings(page) {
  const stage = el("section", undefined, "timing");
  stage.append(el("h3", "最近一页处理耗时"));
  const steps = [
    ["归档读取（含元数据）", "ReadNS"],
    ["解包", "UnpackNS"],
    ["解析与标准化", "DecodeNS"],
    ["事务写入（含等待）", "WriteNS"],
  ];
  const total = page ? steps.reduce((sum, [, key]) => sum + page[key], 0) : 0;
  stage.append(el("div", page ? durationText(total) : "暂无", "measure"));
  stage.append(
    el(
      "p",
      page
        ? "请求 #" + page.RequestID + "，解析 " + page.Samples + " 个样本"
        : "当前进程完成首个指标页后显示各阶段耗时。",
      "sub",
    ),
  );
  const list = el("dl", undefined, "trace");
  for (const [name, key] of steps) {
    const row = el("div");
    const value = el("dd");
    if (page) value.append(comparisonBar(page[key], total));
    value.append(el("span", page ? durationText(page[key]) : "暂无"));
    row.append(el("dt", name), value);
    list.append(row);
  }
  stage.append(list);
  return stage;
}
function compression(archive) {
  const region = el("section", undefined, "compression");
  const { RawBytes: raw, StoredBytes: stored } = archive;
  const savings = raw ? ((100 * (raw - stored)) / raw).toFixed(1) + "%" : "暂无";
  region.append(
    el("h3", "响应压缩"),
    el("div", savings, "measure"),
    el("p", "节省比例", "sub"),
  );
  const list = el("dl", undefined, "byte-bars");
  for (const [name, bytes] of [
    ["原始正文", raw],
    ["落盘正文", stored],
  ]) {
    const row = el("div");
    const value = el("dd", byteText(bytes));
    if (raw) value.append(comparisonBar(bytes, raw));
    row.append(el("dt", name), value);
    list.append(row);
  }
  region.append(
    list,
    el(
      "p",
      "最近 " +
        archive.Limit +
        " 次 API 请求中，仍保留正文的响应有 " +
        archive.Bodies +
        " 个。",
      "sub",
    ),
  );
  return region;
}
function configSummary() {
  const cfg = state.Config;
  const strip = el("section", undefined, "config-strip");
  strip.setAttribute("aria-label", "当前接入配置");
  const dbName = {sqlite:"SQLite",mysql:"MySQL",postgres:"PostgreSQL"}[cfg.Database.Driver] || cfg.Database.Driver;
  const total = cfg.Accounts?.length || 0;
  const count = cfg.Outputs?.length || 0;
  for (const [name,value,detail,href] of [
    ["采集来源",total + " 个账号",total ? "查看已接入的云账号" : "百度智能云 BCM", "#accounts"],
    ["本地存储",dbName,"标准样本保留 " + cfg.Storage.SampleDays + " 天", "#storage"],
    ["监控输出","Prometheus","抓取端点 /metrics，" + count + " 个推送目的端", "#outputs"],
  ]) {
    const link = el("a");
    link.href = href;
    link.append(el("span",name),el("strong",value),el("small",detail));
    strip.append(link);
  }
  return strip;
}
function renderOverview() {
  const heading = el("div", undefined, "heading");
  const intro = el("div");
  const stamp = el("p", "", "source");
  intro.append(el("h2", "运行概览"), stamp);
  const refresh = button("刷新状态", update);
  heading.append(intro, refresh);
  const body = el("div", undefined, "overview");
  panel.append(heading, body);
  async function update() {
    if (refresh.disabled) return;
    refresh.disabled = true;
    body.setAttribute("aria-busy", "true");
    if (!body.hasChildNodes()) stamp.textContent = "正在读取…";
    try {
      const data = await request(null, "/api/overview");
      if (!body.isConnected || !state) return;
      const detail = el("div", undefined, "instrument");
      detail.append(pageTimings(data.Page), compression(data.Archive));
      // Preserve keyboard focus on the next action when polling replaces its row.
      const focused = body.contains(document.activeElement) && document.activeElement.getAttribute("href");
      body.replaceChildren(collectionStatus(data), configSummary());
      if (data.Page || data.Archive.Bodies) body.append(detail);
      if (focused) {
        const link = [...body.querySelectorAll("a")].find(a => a.getAttribute("href") === focused);
        if (link) link.focus({ preventScroll: true });
        else refresh.focus({ preventScroll: true });
      }
      stamp.textContent =
        "更新于 " + new Date().toLocaleTimeString("zh-CN", { hour12: false });
    } catch (e) {
      if (body.isConnected && state)
        stamp.textContent = e.message + "，请重试。";
    } finally {
      body.removeAttribute("aria-busy");
      refresh.disabled = false;
    }
  }
  pollView(update);
}

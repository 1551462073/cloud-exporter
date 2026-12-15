"use strict";

function renderScrapeSetup(listen) {
  const group = el("section", undefined, "scrape-setup");
  // A wildcard bind accepts loopback connections, but is not a scrape target.
  const target = listen.replace(/^(?:0\.0\.0\.0)?:/, "127.0.0.1:")
    .replace(/^\[::\]:/, "[::1]:");
  group.append(el("h3", "Prometheus 抓取"),
    el("p", "在 Prometheus 的 scrape_configs 中添加此任务并重新加载配置，然后在 Targets 页面查看抓取状态。", "sub"));
  const snippet = el("pre");
  const yaml = "scrape_configs:\n  - job_name: cloud-exporter\n    metrics_path: /metrics\n    static_configs:\n      - targets: [" + JSON.stringify(target) + "]";
  snippet.append(el("code", yaml));
  const address = "http://" + target + "/metrics";
  const endpoint = el("p", undefined, "endpoint");
  endpoint.append(el("span", "抓取地址"), el("code", address));
  try {
    const url = new URL(address);
    const open = el("a", "打开指标端点");
    open.href = url.href;
    open.target = "_blank";
    open.rel = "noopener noreferrer";
    endpoint.append(open);
  } catch {
    // Browsers may not accept a scoped IPv6 bind address as a URL.
  }
  const disclosure = el("details",undefined,"scrape-config");
  disclosure.open = true;
  const title = el("summary","抓取配置示例");
  const copy = button("复制配置",async () => {
    try {
      await navigator.clipboard.writeText(yaml);
      note("Prometheus 抓取配置已复制。");
    } catch {
      const range = document.createRange();
      range.selectNodeContents(snippet);
      const selection = window.getSelection();
      selection.removeAllRanges(); selection.addRange(range);
      note("配置已选中，请使用系统复制快捷键。");
    }
  }, "quiet");
  const tools = el("div",undefined,"snippet-tools");
  tools.append(copy);
  disclosure.append(title,snippet,tools);
  group.append(endpoint, disclosure,
    el("p", "跨主机或容器部署时，请填写 Prometheus 能访问的地址。浏览器打开端点也会留下一条抓取记录。", "help"));
  panel.append(group);
}

function renderDeliveries() {
  const section = el("section", undefined, "delivery-log");
  const heading = el("div", undefined, "heading output-heading");
  const refresh = button("刷新记录", update);
  heading.append(el("h3", "最近收发记录"), refresh);
  const body = el("div");
  const info = el("p", "正在读取…", "sub");
  section.append(heading, info, body);
  panel.append(section);
  const kinds = { scrape: "抓取", push: "推送", late_or_superseded: "迟到或已覆盖的样本" };
  const reasons = {
    served: "已返回", head: "仅响应 HEAD", write_failed: "响应写入失败",
    snapshot_failed: "快照失败", acknowledged: "接收端已确认",
    rejected: "接收端拒绝，批次阻塞", retry: "等待重试", retained_locally: "仅保留在本地",
  };
  async function update() {
    if (refresh.disabled) return;
    refresh.disabled = true;
    try {
      const attempts = await request(null, "/api/deliveries");
      if (!body.isConnected || !state) return;
      if (!attempts.length) {
        info.textContent = "尚无收发记录。首次访问 /metrics 或尝试推送后会在这里显示。";
        body.replaceChildren();
        return;
      }
      info.textContent = "按请求开始时间倒序，最多显示 12 条。";
      const table = el("table", undefined, "records delivery-records");
      const labels = ["开始时间", "方式", "来源或目的端", "样本数", "结果"];
      const header = table.createTHead().insertRow();
      for (const name of labels) {
        const cell = el("th", name);
        cell.scope = "col";
        header.append(cell);
      }
      const rows = table.createTBody();
      for (const a of attempts) {
        const row = rows.insertRow();
        const outcome = (reasons[a.Reason] || a.Reason || "结果待确认") +
          (a.HTTP ? " · HTTP " + a.HTTP : "");
        const fields = [new Date(a.Started * 1000).toLocaleString("zh-CN", { hour12: false }),
          kinds[a.Kind] || a.Kind, a.Peer || "未知", a.Samples ?? "—", outcome];
        fields.forEach((value, index) => {
          const cell = row.insertCell();
          cell.dataset.label = labels[index];
          cell.textContent = value;
        });
      }
      body.replaceChildren(table);
    } catch (e) {
      if (body.isConnected) info.textContent = e.message + "，请重试。";
    } finally {
      refresh.disabled = false;
    }
  }
  pollView(update);
}

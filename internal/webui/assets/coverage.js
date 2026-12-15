"use strict";

function coverageURL(account, filters = new URLSearchParams()) {
  const query = new URLSearchParams();
  const provider = filters.get("provider") || state.Config.Accounts?.find(a => a.ID === account)?.Provider;
  if (provider) query.set("provider", provider);
  if (account) query.set("account", account);
  for (const key of ["q", "filter"]) {
    if (filters.get(key)) query.set(key, filters.get(key));
  }
  return query.size ? "#coverage?" + query : "#coverage";
}

function taskURL(account, scope, mode, filters) {
  const params = new URLSearchParams({product: scope, mode});
  for (const key of ["provider","q","filter"]) {
    if (filters.get(key)) params.set(key,filters.get(key));
  }
  return "#collection/products/" + encodeURIComponent(account) + "?" + params;
}

function coverageResult(groups) {
  const states = new Set(groups.map(g => g.State));
  const targets = groups.reduce((n,g) => n + g.Targets, 0);
  const sampled = groups.find(g => g.State === "samples")?.Targets || 0;
  const checked = groups.reduce((last,g) => Math.max(last,g.Checked), 0);
  const result = {targets, sampled, checked};
  for (const [key, label, kind] of [
    ["denied","权限拒绝","issue"], ["failed","检查失败","issue"],
    ["missing_scope","目录缺少产品","issue"], ["samples","有样本","samples"],
    ["empty","窗口无样本","empty"], ["empty_metric_catalog","无匹配指标","empty"],
    ["empty_resource_catalog","资源目录为空","empty"], ["collecting","等待窗口完成","pending"],
    ["catalog","已发现指标","pending"], ["filtered","已过滤","pending"],
  ]) {
    if (states.has(key)) return {...result, label, kind};
  }
  return {...result, label: "尚无检查记录", kind: "pending"};
}

function renderCoverage(params) {
  const accounts = state.Config.Accounts || [];
  const catalogs = state.Catalogs;
  const requestedAccount = params.get("account");
  const linked = requestedAccount && accounts.find(a => a.ID === requestedAccount);
  const provider = params.get("provider") || linked?.Provider || accounts[0]?.Provider || Object.keys(catalogs)[0];
  if (!provider) {
    panel.append(el("h2", "产品覆盖"), el("p", "暂无已接入的云厂商。", "sub"));
    return;
  }
  const known = Object.hasOwn(catalogs, provider);
  if (!known || (requestedAccount && linked?.Provider !== provider)) {
    const empty = el("section",undefined,"workspace-empty");
    const reason = known ? catalogs[provider].Name + " 下没有账号 " + requestedAccount + "。" : "云厂商 " + provider + " 尚未接入。";
    const back = known ? coverageURL(null, new URLSearchParams({provider})) : "#coverage";
    empty.append(el("h2","产品覆盖"), el("p",reason,"sub"), taskLink("重新选择", back));
    panel.append(empty);
    return;
  }
  const cloudAccounts = accounts.filter(a => a.Provider === provider);
  const account = linked || cloudAccounts[0];
  const catalog = catalogs[provider];
  const products = Object.entries(catalog.Products);
  const selected = new Set(account?.Scopes || []);
  const paused = new Set((account?.Products || []).filter(rule => rule.Disabled).map(rule => rule.Scope));
  const intro = el("div");
  intro.append(el("h2","产品覆盖"), el("p", account
    ? "显示留存的目录和增量采集检查结果，含策略变更前的记录。"
    : catalog.Name + " 尚未添加云账号。下方为厂商支持的产品，接入账号后可查看采集结果。", "source"));
  const heading = el("div", undefined, "heading");
  const refresh = button("刷新覆盖", load);
  const add = el("a", "添加云账号", "link-action");
  heading.append(intro, account ? refresh : add);

  const tools = el("div", undefined, "coverage-tools");
  const cloud = field(tools, "CoverageProvider", "云厂商", provider, {
    choices: Object.entries(catalogs).map(([id, c]) => [id, c.Name]),
  });
  cloud.onchange = () => { location.hash = coverageURL(null, new URLSearchParams({provider: cloud.value})); };
  if (account) {
    const selector = field(tools,"CoverageAccount","云账号",account.ID,{
      choices:cloudAccounts.map(a => [a.ID, a.ID]),
    });
    selector.onchange = () => { location.hash = coverageURL(selector.value, filterParams()); };
  }
  const search = field(tools,"CoverageSearch","查找产品",params.get("q") || "",{
    type:"search", placeholder:"产品名、标识或分类",
  });
  const filters = [["scope","账号范围"], ["samples","有样本"], ["issue","需排查"], ["empty","无样本"],
    ["pending","等待结果"], ["all","厂商全部产品"]];
  const filter = account ? field(tools,"CoverageState","显示范围",params.get("filter") || "scope",{choices:filters}) : null;
  if (filter && !filter.value) filter.value = "scope";
  const summary = el("p", "", "coverage-summary");
  summary.setAttribute("role","status");
  const body = el("div", undefined, "coverage-body");
  const issue = el("p", "", "run-issue");
  issue.hidden = true;
  panel.append(heading,tools,issue,summary,body);
  let groups = new Map();
  let ready = !account, failed = false, refreshAgain = false;

  function filterParams() {
    const query = new URLSearchParams({provider});
    if (account) query.set("account",account.ID);
    if (search.value) query.set("q",search.value);
    if (filter && filter.value !== "scope") query.set("filter",filter.value);
    return query;
  }
  function applyFilter() {
    const query = filterParams();
    if (!account) add.href = "#accounts/new?" + query;
    route = "#coverage?" + query;
    history.replaceState({cePosition:position}, "", route);
    draw();
  }

  function draw() {
    body.replaceChildren();
    if (!ready) {
      summary.textContent = failed ? "读取覆盖记录失败，请刷新重试。" : "正在读取覆盖记录…";
      return;
    }
    const needle = search.value.trim().toLocaleLowerCase();
    const table = el("table",undefined,"records coverage-records");
    table.append(el("caption", "产品覆盖明细", "sr-only"));
    const columns = account ? ["云产品","最近检查结果","有样本目标 / 已检查目标","最近检查","操作"] : ["云产品","产品分类"];
    const head = table.createTHead().insertRow();
    for (const name of columns) {
      const th = el("th",name); th.scope = "col"; head.append(th);
    }
    const rows = table.createTBody();
    const entries = products.map(([scope, product]) => {
      const outside = !!selected.size && !selected.has(scope);
      return {scope,product,outside, disabled: paused.has(scope), ...coverageResult(groups.get(scope) || [])};
    }).filter(row => {
      if (filter && filter.value !== "all" && row.outside) return false;
      if (filter && !["scope","all"].includes(filter.value) && (row.disabled || row.kind !== filter.value)) return false;
      return [row.scope,row.product.Name,row.product.Group].some(v => v.toLocaleLowerCase().includes(needle));
    }).sort((a,b) => {
      const priority = r => r.outside || r.disabled ? 2 : r.kind === "issue" ? 0 : 1;
      return priority(a) - priority(b) || a.product.Group.localeCompare(b.product.Group,"zh-CN") || a.scope.localeCompare(b.scope);
    });
    summary.textContent = (catalog?.Name || provider) + "　显示 " + entries.length + " / " + products.length + " 个产品";
    if (!entries.length) {
      const empty = el("div",undefined,"workspace-empty");
      empty.append(el("h3","没有匹配的产品"),button("清除筛选", () => { search.value=""; if (filter) filter.value="scope"; applyFilter(); }));
      body.append(empty);
      return;
    }
    const currentFilters = filterParams();
    for (const p of entries) {
      const tr = rows.insertRow();
      const cell = i => {
        const td = tr.insertCell();
        td.dataset.label = columns[i];
        return td;
      };
      cell(0).append(el("strong", p.product.Name),el("code",p.scope));
      if (!account) {cell(1).textContent=p.product.Group; continue;}
      const status = cell(1);
      const badge = el("span",p.label,"outcome");
      badge.dataset.kind = p.kind;
      status.append(badge);
      if (p.disabled || p.outside) status.append(el("small",p.outside ? "账号范围外" : "策略已暂停"));
      cell(2).textContent = p.targets ? p.sampled + " / " + p.targets : "—";
      cell(3).textContent = p.checked ? new Date(p.checked*1000).toLocaleString("zh-CN",{month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit",hour12:false}) : "—";
      const actions = cell(4);
      if (p.outside) {
        actions.append(taskLink("编辑范围", "#accounts/edit/" + encodeURIComponent(account.ID) + "?" + currentFilters));
        continue;
      }
      if (!p.disabled) {
        const run = button("立即采集", () => startProductTask(account, p.scope, null, currentFilters), "quiet collect-now");
        run.setAttribute("aria-label", "立即采集 " + p.product.Name);
        run.dataset.taskControl = "";
        run.disabled = !!activeTask?.controller;
        actions.append(run);
        if (catalog.HistoryRetentionDays) {
          const link = taskLink("补采", taskURL(account.ID, p.scope, "history", currentFilters));
          link.setAttribute("aria-label", "补采 " + p.product.Name);
          actions.append(link);
        }
      }
      const policy = taskLink(p.disabled ? "编辑暂停策略" : "策略", taskURL(account.ID, p.scope, "policy", currentFilters));
      policy.setAttribute("aria-label", "编辑策略 " + p.product.Name);
      actions.append(policy);
    }
    body.append(table);
  }

  async function load() {
    if (!account) return;
    if (refresh.disabled) { refreshAgain = true; return; }
    refresh.disabled = true;
    try {
      const result = await request(null, "/api/coverage?" + new URLSearchParams({provider, account: account.ID}));
      if (!body.isConnected) return;
      groups = new Map();
      for (const g of result) {
        if (!groups.has(g.Scope)) groups.set(g.Scope,[]);
        groups.get(g.Scope).push(g);
      }
      ready = true; failed = false;
      issue.hidden = true;
      if (!groups.size) {
        // Discovery failures can happen before BCM returns any product rows.
        draw();
        const overview = await request(null, "/api/overview").catch(() => null);
        const last = overview?.Issue;
        if (body.isConnected && last?.Account === account.ID && last.Stage === "discovery") {
          issue.replaceChildren(document.createTextNode("此账号最近一次发现指标失败。" +
            [last.Action, last.HTTP && "HTTP " + last.HTTP, last.Code].filter(Boolean).join(" · ") + " "),
            taskLink("检查账号设置", "#accounts/edit/" + encodeURIComponent(account.ID) + "?" + filterParams()));
          issue.hidden = false;
        }
      }
    } catch {
      ready = false; failed = true;
    } finally {
      refresh.disabled = false;
      if (body.isConnected) {
        draw();
        if (refreshAgain) { refreshAgain = false; load(); }
      }
    }
  }
  body.addEventListener("collection-finished", event => {
    if (event.detail === account?.ID) load();
  });
  search.oninput = applyFilter;
  if (filter) filter.onchange = applyFilter;
  applyFilter();
  if (account) load();
}

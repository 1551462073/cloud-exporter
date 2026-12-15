"use strict";
const select = (s) => document.querySelector(s);
const panel = select("#panel"),
  message = select("#message");
const sections = {
  overview: "运行概览",
  coverage: "产品覆盖",
  accounts: "云账号",
  collection: "采集策略",
  storage: "存储设置",
  outputs: "监控输出",
};
const collectFields = [
  ["Interval", "调度间隔（秒）", 1],
  ["Delay", "云端数据延迟（秒）", 0],
  ["Lookback", "回看窗口（秒）", 1],
  ["Discovery", "目录刷新间隔（秒）", 1],
  ["Workers", "采集并发数", 1, 128],
  ["QPS", "每账号每秒请求数", 1, 10000],
  ["Stale", "快照有效期（秒）", 1],
];
const storageFields = [
  ["RawDays", "API 正文保留（天）", 1],
  ["SampleDays", "标准样本保留（天）", 1],
  ["AuditDays", "收发记录保留（天）", 1],
  ["StageHours", "已完成中间态保留（小时）", 1],
  ["CompressBytes", "尝试压缩的最小字节数", 0],
  ["MaxMiB", "暂停新采集的容量阈值（MiB）", 1],
];
let state,
  pendingSave,
  dirty = false,
  loadingRoute = false,
  screen = 0,
  session = 0,
  route = "",
  position = history.state?.cePosition ?? 0,
  viewRevision,
  pollTimer,
  activeTask,
  key = sessionStorage.getItem("ce.console") || "";
function el(tag, text, cls) {
  const n = document.createElement(tag);
  if (text !== undefined) n.textContent = text;
  if (cls) n.className = cls;
  return n;
}
function button(label, fn, cls) {
  const b = el("button", label, cls);
  b.type = "button";
  b.addEventListener("click", fn);
  return b;
}
function note(text, error = false) {
  message.replaceChildren(document.createTextNode(text));
  message.toggleAttribute("data-error", error);
}
function setKeyVisibility(show) {
  select("#key").type = show ? "text" : "password";
  const toggle = select("#show-key");
  toggle.textContent = show ? "隐藏" : "显示";
  toggle.setAttribute("aria-pressed", String(show));
}
select("#show-key").onclick = () => setKeyVisibility(select("#key").type === "password");
function loginView() {
  setKeyVisibility(false);
  stopTask();
  session++;
  screen++;
  clearInterval(pollTimer);
  pendingSave = null;
  dirty = false;
  loadingRoute = false;
  route = "";
  panel.replaceChildren();
  state = null;
  document.title = "Cloud Exporter 控制台";
  key = "";
  sessionStorage.removeItem("ce.console");
  select("#console").hidden = true;
  select("#logout").hidden = true;
  select("#login").hidden = false;
}
async function request(change, path = "/api/settings", signal) {
  const owner = session;
  const opts = {
    method: change ? "POST" : "GET",
    headers: { Authorization: "Bearer " + key },
    cache: "no-store",
    credentials: "omit",
    signal,
  };
  if (change) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(change);
  }
  const res = await fetch(path, opts);
  if (!res.ok) {
    const e = new Error((await res.text()).trim() || "无法读取配置");
    e.status = res.status;
    if (res.status === 401 && owner === session) {
      loginView();
      note(e.message, true);
      select("#key").focus();
    }
    throw e;
  }
  return res.json();
}
async function load() {
  const owner = session, source = screen;
  try {
    const next = await request();
    if (owner !== session || source !== screen) return;
    state = next;
    sessionStorage.setItem("ce.console", key);
    select("#login").hidden = true;
    select("#console").hidden = false;
    select("#logout").hidden = false;
    select("#key").value = "";
    note("");
    render();
  } catch (e) {
    if (owner === session && source === screen) note(e.message, true);
  }
}
select("#auth").addEventListener("submit", async (e) => {
  e.preventDefault();
  key = select("#key").value.trim();
  session++;
  const b = e.submitter || select("#auth .primary");
  b.disabled = true;
  note("正在连接…");
  try {
    await load();
  } finally {
    b.disabled = false;
  }
});
select("#logout").onclick = () => {
  if (!canLeave()) return;
  if (activeTask?.controller && !confirm("退出会中断当前产品任务，继续退出？")) return;
  loginView();
  note("");
  select("#key").focus();
};
async function save(change, section, afterSave) {
  if (activeTask?.controller) {
    note("当前产品任务正在执行，完成或取消后可以保存设置。", true);
    return;
  }
  if (pendingSave) {
    note("上一项设置正在保存，请稍后再提交。");
    return;
  }
  const owner = session, source = screen;
  const controls = [...panel.querySelectorAll("button:enabled, input:enabled, select:enabled")];
  pendingSave = { screen: source };
  controls.forEach((c) => (c.disabled = true));
  note("正在保存…");
  try {
    const next = await request({
      Revision: viewRevision,
      Section: section,
      ...change,
    });
    if (owner !== session) return;
    state = next;
    if (source !== screen) {
      // Keep the revision and values of any editor opened during the request.
      if (!loadingRoute && !panel.querySelector("form")) render();
      return;
    }
    const accountCreated = section === "accounts" && change.Action === "create";
    history.replaceState({cePosition: position}, "", afterSave?.route || (accountCreated ? coverageURL(change.ID) : "#" + section));
    render();
    if (afterSave) note(afterSave.message);
    else if (accountCreated) note("账号 " + change.ID + " 已保存。采集器会按新配置发现指标，结果将在此更新。");
    else if (change.Action === "reset") note("已恢复默认或文件配置。");
    else if (change.Action === "delete") note("已移除 " + change.ID + "。");
    else if (section === "outputs") note("推送目的端已保存。后续采到的样本会进入发送队列。");
    else note("已保存，设置已生效。");
  } catch (e) {
    if (owner !== session) return;
    if (source !== screen) {
      note("「" + sections[section] + "」保存失败。" + e.message, true);
      return;
    }
    note(e.message, true);
    if (e.status === 409) message.append(" ", button("载入最新配置", () => {
      if (canLeave()) load();
    }));
  } finally {
    if (owner === session) pendingSave = null;
    controls.forEach((c) => (c.disabled = false));
  }
}
function stopTask() {
  activeTask?.controller?.abort();
  activeTask = null;
  renderTaskStatus();
}
function canLeave() {
  if (pendingSave?.screen === screen)
    return confirm("保存请求已发出。离开后请在对应页面核对结果，继续离开？");
  return !dirty || confirm("放弃本页尚未保存的修改？");
}
for (const event of ["input", "change"]) {
  panel.addEventListener(event, e => { if (e.target.closest(".settings-form")) dirty = true; });
}
window.addEventListener("beforeunload", (event) => {
  if (dirty || pendingSave || activeTask?.controller) {
    event.preventDefault();
    event.returnValue = true;
  }
});

// Refresh only the mounted view. Manual and automatic reads share a single flight.
function pollView(update) {
  update();
  pollTimer = setInterval(() => { if (!document.hidden) update(); }, 5000);
}
function field(box, name, label, value = "", options = {}) {
  const wrap = el("div", undefined, "field" + (options.wide ? " wide" : ""));
  const l = el("label", label);
  l.htmlFor = "f-" + name;
  wrap.append(l);
  let input;
  if (options.choices) {
    input = el("select");
    for (const [v, t] of options.choices) {
      const option = el("option", t);
      option.value = v;
      input.append(option);
    }
  } else {
    input = el("input");
    input.type = options.type || "text";
  }
  input.name = name;
  input.id = l.htmlFor;
  input.value = value ?? "";
  input.required = !!options.required;
  if (options.min !== undefined) input.min = options.min;
  if (options.max !== undefined) input.max = options.max;
  if (options.readonly) input.readOnly = true;
  if (options.placeholder) input.placeholder = options.placeholder;
  if (input.type === "password") input.autocomplete = "new-password";
  wrap.append(input);
  if (options.help) {
    const hint = el("p", options.help, "help");
    hint.id = input.id + "-help";
    input.setAttribute("aria-describedby", hint.id);
    wrap.append(hint);
  }
  box.append(wrap);
  return input;
}
function header(title, section) {
  const h = el("div", undefined, "heading"),
    titles = el("div");
  titles.append(el("h2", title));
  titles.append(
    el(
      "p",
      state.Overrides[section]
        ? "当前使用 Web 设置"
        : "当前使用默认值或文件配置",
      "source",
    ),
  );
  h.append(titles);
  panel.append(h);
  return h;
}
function resetButton(section) {
  return button(
    "恢复默认或文件配置",
    () => {
      if (
        confirm(
          "恢复「" +
            sections[section] +
            "」的默认值或启动文件配置？本页保存的覆盖设置将移除。",
        )
      )
        save({ Action: "reset" }, section);
    },
    "quiet reset",
  );
}
function formGroup(form, title) {
  const group = el("fieldset", undefined, "setting-group");
  group.append(el("legend", title));
  const grid = el("div", undefined, "fields");
  group.append(grid);
  form.append(group);
  return grid;
}
function quantitative(section) {
  const collecting = section === "collection";
  const type = collecting ? "Collection" : "Storage";
  const values = state.Config[type];
  const schema = collecting ? collectFields : storageFields;
  const groups = collecting
    ? [
        ["时间窗口", ["Interval", "Delay", "Lookback", "Discovery", "Stale"]],
        ["并发与限流", ["Workers", "QPS"]],
      ]
    : [
        ["数据保留", ["RawDays", "SampleDays", "AuditDays", "StageHours"]],
        ["压缩与容量", ["CompressBytes", "MaxMiB"]],
      ];
  header(collecting ? "全局采集默认值" : sections[section], section);
  if (collecting) productLinks();
  if (!collecting) {
    const path = el("p", undefined, "endpoint");
    path.append(el("span", "存储后端"), el("code", state.Config.Database.Driver), el("span", state.Config.Database.Driver === "sqlite" ? "数据库路径" : "本机管理目录"), el("code", state.Config.Database.Driver === "sqlite" ? values.Path : values.Path + ".web"));
    panel.append(path);
  }
  const form = el("form", undefined, "settings-form");
  for (const [title, names] of groups) {
    const grid = formGroup(form, title);
    for (const [name, label, min, max] of schema.filter(([name]) =>
      names.includes(name),
    )) {
      field(grid, name, label, values[name], {
        type: "number",
        min,
        max,
        required: true,
      });
    }
  }
  if (!collecting)
    form.append(
      el(
        "p",
        "缩短保留期将在下次清理时生效。未转换页面和未确认批次会继续保留。",
        "help retention",
      ),
    );
  const actions = el("div", undefined, "actions");
  actions.append(el("button", "保存设置", "primary"));
  if (state.Overrides[section]) actions.append(resetButton(section));
  form.append(actions);
  panel.append(form);
  form.onsubmit = (e) => {
    e.preventDefault();
    const v = {};
    for (const [name] of schema) v[name] = Number(form.elements[name].value);
    save({ Action: "update", [type]: v }, section);
  };
}
function list(section) {
  const account = section === "accounts";
  const items = state.Config[account ? "Accounts" : "Outputs"] || [];
  const label = account ? "账号" : "目的端";
  const h = header(account ? "采集账号" : "Prometheus 输出", section);
  let toolbar = h;
  if (!account) {
    renderScrapeSetup(state.Config.Listen);
    toolbar = el("div", undefined, "heading output-heading");
    toolbar.append(el("h3", "Remote Write 主动推送"));
    panel.append(toolbar);
  }
  toolbar.append(
    button(
      "添加" + label,
      () => (location.hash = section + "/new"),
      account ? "primary add" : "add",
    ),
  );
  const table = el("table", undefined, "records" + (account ? " account-records" : ""));
  table.append(
    el("caption", account ? "采集账号列表" : "输出目的端列表", "sr-only"),
  );
  const columns = account
    ? ["账号别名", "云厂商", "地域", "产品范围", "操作"]
    : ["目的端别名", "接收地址", "操作"];
  const titles = table.createTHead().insertRow();
  for (const title of columns) {
    const th = el("th", title);
    th.scope = "col";
    titles.append(th);
  }
  const rows = table.createTBody();
  if (!items.length) {
    const empty = rows.insertRow().insertCell();
    empty.colSpan = columns.length;
    empty.className = "empty";
    empty.textContent = account
      ? "尚未添加云账号。添加后将开始发现并采集指标。"
      : "尚未配置主动推送。需要发送带云端时间戳的样本时，可添加目的端。";
  }
  for (const item of items) {
    const row = rows.insertRow();
    const fields = account
      ? [
          item.ID,
          state.Catalogs[item.Provider].Name,
          (item.Regions || []).join("、"),
          (item.Scopes || []).map(id => state.Catalogs[item.Provider].Products[id]?.Name || id + "（未收录）").join("、") || "全部支持的产品",
        ]
      : [item.ID, item.URL];
    fields.forEach((value, i) => {
      const cell = row.insertCell();
      cell.dataset.label = columns[i];
      cell.append(el(i === 0 ? "strong" : "span", value));
    });
    const actions = el("div", undefined, "list-actions");
    actions.append(
      button(
        "编辑",
        () =>
          (location.hash = section + "/edit/" + encodeURIComponent(item.ID)),
        "quiet",
      ),
      button(
        "移除",
        () => {
          const consequence = account
            ? "该账号将停止采集。"
            : "尚未确认的发送记录会保留。";
          if (confirm("移除「" + item.ID + "」？" + consequence))
            save({ Action: "delete", ID: item.ID }, section);
        },
        "quiet danger",
      ),
    );
    if (account) {
      const link = el("a","产品覆盖","table-link");
      link.href = coverageURL(item.ID);
      link.setAttribute("aria-label","查看 " + item.ID + " 的产品覆盖");
      actions.prepend(link);
    }
    row.insertCell().append(actions);
  }
  panel.append(table);
  if (state.Overrides[section]) panel.append(resetButton(section));
  if (!account) renderDeliveries();
}
function credentialFields(container, account, item, editing, optionsGrid) {
  const choices = account
    ? [
        ["inline", "直接录入"],
        ["env", "环境变量"],
        ["file", "挂载文件"],
      ]
    : [
        ["none", "无需认证"],
        ["inline", "直接录入令牌"],
        ["env", "环境变量"],
        ["file", "挂载文件"],
      ];
  if (editing) choices.unshift(["keep", "保留现有凭证"]);
  const mode = field(optionsGrid || container, "Mode", "凭证来源", choices[0][0], {
    choices,
    wide: true,
  });
  const area = el("div", undefined, "mode");
  container.append(area);
  const tokenArea = optionsGrid && el("div", undefined, "wide");
  if (tokenArea) optionsGrid.append(tokenArea);
  function draw() {
    area.replaceChildren();
    if (tokenArea) {
      tokenArea.replaceChildren();
      tokenArea.hidden = mode.value !== "inline";
    }
    const grid = el("div", undefined, "fields");
    area.append(grid);
    if (mode.value === "inline") {
      if (account) {
        field(grid, "AccessKey", "Access Key", "", {
          type: "password",
          required: true,
        });
        field(grid, "SecretKey", "Secret Key", "", {
          type: "password",
          required: true,
        });
        field(tokenArea || grid, "SessionToken", "临时 Session Token（可选）", "", {
          type: "password",
          wide: true,
        });
      } else
        field(grid, "Bearer", "Bearer Token", "", {
          type: "password",
          required: true,
          wide: true,
        });
      area.append(
        el(
          "p",
          "凭证保存在仅运行用户可读的本机文件中，保存后页面不会回显。",
          "help",
        ),
      );
    } else if (mode.value === "env") {
      if (account) {
        field(
          grid,
          "AKEnv",
          "Access Key 变量名",
          item.AKEnv || "BCE_ACCESS_KEY_ID",
          { required: true },
        );
        field(
          grid,
          "SKEnv",
          "Secret Key 变量名",
          item.SKEnv || "BCE_SECRET_ACCESS_KEY",
          { required: true },
        );
        field(
          grid,
          "TokenEnv",
          "临时令牌变量名（可选）",
          item.TokenEnv || "BCE_SESSION_TOKEN",
        );
      } else
        field(grid, "TokenEnv", "令牌变量名", item.TokenEnv || "", {
          required: true,
        });
    } else if (mode.value === "file")
      field(
        grid,
        account ? "CredentialFile" : "TokenFile",
        "受限凭证文件路径",
        item.CredentialFile || item.TokenFile || "",
        { wide: true, required: true },
      );
  }
  mode.onchange = draw;
  draw();
}
function suggestedAccountID(provider) {
  const prefix = provider === "baidu_bcm" ? "baidu" : provider;
  const ids = new Set((state.Config.Accounts || []).map(a => a.ID));
  let candidate = prefix;
  for (let n = 2; ids.has(candidate); n++) candidate = prefix + "-" + n;
  return candidate;
}
function editor(section, item, editing, params) {
  const account = section === "accounts",
    label = account ? "云账号" : "输出目的端";
  const h = header((editing ? "编辑" : "添加") + label, section);
  const fromCoverage = account && (editing ? params.get("account") === item.ID : !!item.Provider);
  const back = fromCoverage ? coverageURL(item.ID, params) : "#" + section;
  h.append(taskLink(fromCoverage ? "返回产品覆盖" : "返回列表", back));
  const form = el("form", undefined, "settings-form");
  const creatingAccount = account && !editing;
  const options = creatingAccount ? el("details") : form;
  let credentials, optionsGrid;
  if (creatingAccount) {
    h.querySelector(".source").textContent = "默认采集北京（bj）地域的全部支持产品，可在高级设置中调整。";
    credentials = formGroup(form, "账号接入");
    options.append(el("summary", "高级设置"));
    form.append(options);
    optionsGrid = formGroup(options, "凭证选项");
  }
  const grid = formGroup(options, account ? "账号信息" : "连接信息");
  const alias = field(
    grid,
    "ID",
    account ? "账号别名" : "目的端别名",
    item.ID || (!account && !state.Config.Outputs?.length ? "primary" : ""),
    { required: !creatingAccount, readonly: editing, help: creatingAccount ? "留空自动命名，保存后固定。" : editing ? "此标识用于关联历史记录。" : "使用字母或数字开头，可包含点、短横线和下划线。保存后固定。" },
  );
  const credentialGrid = credentials || formGroup(form, "访问凭证");
  const readProducts = account && accountProductFields(options, credentials || grid, item, editing);
  credentialFields(credentialGrid, account, item, editing, optionsGrid);
  if (creatingAccount) {
    const suggest = () => { alias.placeholder = suggestedAccountID(form.elements.Provider.value); };
    form.elements.Provider.addEventListener("change", suggest);
    suggest();
  }
  if (account) {
    field(grid, "Regions", "地域", (item.Regions || ["bj"]).join(", "), {
      required: true,
      help: "多个地域用逗号分隔。BCM 目录指定固定地域的产品按目录采集。",
    });
    let extra = grid;
    if (editing) {
      const advanced = el("details");
      advanced.append(el("summary", "统计方式和角色"));
      extra = el("div", undefined, "fields");
      advanced.append(extra);
      grid.append(advanced);
    }
    field(
      extra,
      "Statistics",
      "统计方式",
      (item.Statistics || ["avg"]).join(", "),
      { help: "avg、max、min、sum、count" },
    );
    field(extra, "Role", "STS 角色（可选）", item.Role || "", {
      placeholder: "账号ID/角色名",
    });
  } else {
    field(grid, "URL", "Remote Write 接收地址", item.URL || "", {
      type: "url",
      required: true,
      placeholder: "https://prom.example.com/api/v1/write",
    });
    field(grid, "SendLateHistory", "历史补采投递", item.SendLateHistory ? "late" : "ordered", {
      choices: [["ordered", "仅顺序写入"], ["late", "允许补写较早的缺失时间点"]],
      help: "开启前请在接收端配置覆盖补采范围的乱序接收窗口。",
    });
  }
  const actions = el("div", undefined, "actions");
  actions.append(
    el("button", account && !editing ? "保存并查看产品覆盖" : "保存并应用", "primary"),
    button("取消", () => (location.hash = back)),
  );
  form.append(actions);
  panel.append(form);
  form.onsubmit = (e) => {
    e.preventDefault();
    const v = Object.fromEntries(new FormData(form));
    const csv = (s) => (s || "").split(/[,，、\s]+/).filter(Boolean);
    const credential = {
      Mode: v.Mode,
      AccessKey: v.AccessKey,
      SecretKey: v.SecretKey,
      SessionToken: v.SessionToken,
      Bearer: v.Bearer,
    };
    const products = account && readProducts();
    if (account && !products) return;
    const record = account
      ? {
          ID: v.ID.trim() || suggestedAccountID(products.Provider),
          ...products,
          Regions: csv(v.Regions),
          Statistics: csv(v.Statistics),
          Role: v.Role.trim(),
          AKEnv: v.AKEnv,
          SKEnv: v.SKEnv,
          TokenEnv: v.TokenEnv,
          CredentialFile: v.CredentialFile,
        }
      : {
          ID: v.ID.trim(),
          Type: item.Type || "prometheus_remote_write",
          URL: v.URL.trim(),
          SendLateHistory: v.SendLateHistory === "late",
          TokenEnv: v.TokenEnv,
          TokenFile: v.TokenFile,
        };
    save(
      {
        Action: editing ? "update" : "create",
        ID: record.ID,
        [account ? "Account" : "Output"]: record,
        Credential: credential,
      },
      section,
      fromCoverage && editing ? {route: back, message: "账号设置已保存并应用。"} : undefined,
    );
  };
}
function render() {
  if (!state) return;
  clearInterval(pollTimer);
  screen++;
  dirty = false;
  loadingRoute = false;
  viewRevision = state.Revision;
  note("");
  const [path, search = ""] = location.hash.slice(1).split("?");
  const params = new URLSearchParams(search);
  let [section, op, id, ...extra] = path.split("/");
  if (!Object.hasOwn(sections, section)) section = "overview";
  const items = section === "accounts" ? state.Config.Accounts : section === "outputs" ? state.Config.Outputs : null;
  const editable = section === "accounts" || section === "outputs";
  const item = editable && op === "edit" && !extra.length && (items || []).find(v => v.ID === id);
  const creating = editable && op === "new" && id === undefined;
  const productRoute = section === "collection" && op === "products" && id && !extra.length;
  const productAccount = productRoute && (state.Config.Accounts || []).find(account => account.ID === id);
  if (productRoute && !productAccount) {
    history.replaceState({cePosition: position}, "", coverageURL(id, params));
    render();
    return;
  }
  route = "#" + section + (productAccount ? "/products/" + id : creating ? "/new" : item ? "/edit/" + item.ID : "");
  const catalogProvider = section === "accounts" && creating && Object.hasOwn(state.Catalogs, params.get("provider")) ? params.get("provider") : "";
  if (section === "coverage" || productAccount || catalogProvider || (section === "outputs" && !op && params.get("view") === "deliveries") || (section === "accounts" && item && params.get("account") === item.ID)) {
    const query = params.toString();
    if (query) route += "?" + query;
  }
  document.title = sections[section] + " / Cloud Exporter";
  if (route !== location.hash || history.state?.cePosition !== position)
    history.replaceState({cePosition: position}, "", route);
  panel.replaceChildren();
  for (const a of document.querySelectorAll("nav a")) {
    if (a.hash === "#" + (productAccount && params.has("product") ? "coverage" : section)) a.setAttribute("aria-current", "page");
    else a.removeAttribute("aria-current");
  }
  if (section === "overview") {
    renderOverview();
    return;
  }
  if (section === "coverage") {
    renderCoverage(params);
    return;
  }
  if (productAccount) {
    productPage(productAccount, params);
    return;
  }
  if (section === "collection" || section === "storage") {
    quantitative(section);
    return;
  }
  if (creating) {
    editor(section, catalogProvider ? {Provider: catalogProvider} : {}, false, params);
    return;
  }
  if (item) {
    editor(section, item, true, params);
    return;
  }
  list(section);
  if (section === "outputs" && params.get("view") === "deliveries") panel.querySelector(".delivery-log")?.scrollIntoView();
  if (editable && op === "edit") note("该记录已不存在，请从列表选择。", true);
}
async function openRoute() {
  // Returning to a config page should include changes made in another tab or in TOML.
  if (location.hash === "#overview") {
    render();
    panel.focus({ preventScroll: true });
    return;
  }
  clearInterval(pollTimer);
  const source = ++screen;
  dirty = false;
  loadingRoute = true;
  route = location.hash;
  note("");
  panel.replaceChildren(el("p", "正在读取最新配置…", "sub"));
  try {
    const latest = await request();
    if (source !== screen || route !== location.hash) return;
    state = latest;
    render();
    panel.focus({ preventScroll: true });
  } catch (e) {
    if (source !== screen) return;
    panel.replaceChildren(el("p", e.message), button("重试", openRoute));
  }
}
window.addEventListener("popstate", () => {
  if (state && route === location.hash && history.state?.cePosition !== undefined)
    position = history.state.cePosition;
});
window.addEventListener("hashchange", () => {
  if (!state || route === location.hash) return;
  const next = history.state?.cePosition ?? position + 1;
  if (history.state?.cePosition === undefined)
    history.replaceState({cePosition: next}, "", location.href);
  if (!canLeave()) {
    history.go(position - next);
    return;
  }
  position = next;
  openRoute();
});
if (key) load();

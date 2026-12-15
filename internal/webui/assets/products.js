"use strict";

function productEditor(form, account, groups, readRange, fixedScope) {
  const group = formGroup(form, "产品采集策略");
  const stack = el("div", undefined, "wide product-rules");
  const hint = el("p", "未单独设置的产品沿用账号与全局设置。", "help");
  const rows = el("div");
  const readers = new Map();
  const selectors = new Map();
  let sequence = 0;
  function refresh() {
    const range = readRange();
    const used = new Set([...selectors.values()].map(({scope}) => scope.value).filter(Boolean));
    for (const {scope, mode} of selectors.values()) {
      const outside = mode.value === "on" && range !== null;
      for (const option of scope.options) {
        if (!option.value) continue;
        option.disabled = option.value !== scope.value &&
          (used.has(option.value) || (outside && !range.includes(option.value)));
      }
      scope.setCustomValidity(outside && scope.value && !range.includes(scope.value)
        ? "此产品超出账号范围，请更换产品、暂停或移除策略。" : "");
    }
  }
  function add(rule) {
    const row = el("fieldset", undefined, "product-rule");
    const legend = el("legend", "新产品策略");
    row.append(legend);
    const grid = el("div", undefined, "fields");
    row.append(grid);
    const prefix = "product-" + (++sequence) + "-";
    const scope = field(grid, prefix+"scope", "云产品", "", {required: true, choices: [["", "请选择产品"]]});
    for (const [group, entries] of groups) {
      const options = el("optgroup");
      options.label = group;
      for (const [id, name] of entries) {
        const option = el("option", name + " · " + id);
        option.value = id;
        options.append(option);
      }
      scope.append(options);
    }
    scope.value = rule.Scope || "";
    if (fixedScope) {
      scope.closest(".field").hidden = true;
      scope.disabled = true;
    }
    if (rule.Scope && !scope.value) {
      scope.value = "";
      grid.append(el("p", "旧策略的产品 " + rule.Scope + " 未收录，请重新选择或移除策略。", "help"));
    }
    function title() { legend.textContent = scope.value ? scope.selectedOptions[0].textContent : "新产品策略"; }
    title();
    const mode = field(grid, prefix+"mode", "采集状态", rule.Disabled ? "off" : "on", {
      choices: [["on", "启用"], ["off", "暂停此产品"]],
    });
    selectors.set(row, {scope, mode});
    scope.onchange = () => { title(); refresh(); };
    mode.onchange = refresh;
    const controls = {};
    for (const [key, label] of [["Regions","产品地域"],["Metrics","指标名"],["Statistics","统计方式"]]) {
      controls[key] = field(grid,prefix+key,label,(rule[key] || []).join(", "),{
        placeholder: key === "Metrics" ? "全部指标" : "继承账号设置",
        help: key === "Regions" ? "多个地域用逗号分隔，固定地域产品按 BCM 目录查询。" :
          key === "Statistics" ? "可填 avg、max、min、sum、count，多个值用逗号分隔。" : "按指标原名匹配，多个名称用逗号分隔。",
      });
    }
    for (const [key, label] of [["Interval","调度间隔"],["Delay","数据延迟"],["Lookback","回看窗口"]]) {
      controls[key] = field(grid,prefix+key,label+"（秒）",rule[key] ?? "",{
        type:"number",min:key==="Delay"?0:1,placeholder:"继承 "+state.Config.Collection[key],
      });
    }
    if (!fixedScope) row.append(button("移除这条策略", () => {
      readers.delete(row); selectors.delete(row); row.remove(); refresh(); dirty = true;
    }, "quiet danger"));
    rows.append(row);
    readers.set(row, () => {
      const result = {Scope: scope.value.trim(), Disabled: mode.value === "off"};
      for (const key of ["Regions","Metrics","Statistics"]) {
        result[key] = controls[key].value.split(/[,，、\s]+/).filter(Boolean);
      }
      for (const key of ["Interval","Delay","Lookback"]) {
        if (controls[key].value !== "") result[key] = controls[key].valueAsNumber;
      }
      return result;
    });
    refresh();
    return scope;
  }
  const saved = account.Products || [];
  stack.append(hint, rows);
  if (fixedScope) {
    add(saved.find(rule => rule.Scope === fixedScope) || {Scope: fixedScope});
    hint.textContent = "留空的字段继承账号或全局设置。";
  } else {
    for (const rule of saved) add(rule);
    stack.append(button("添加产品策略", () => { dirty = true; add({}).focus(); }, "quiet"));
  }
  group.append(stack);
  return {refresh, read: () => Array.from(readers.values(), read => read())};
}

function productLinks() {
  const links = el("div", undefined, "endpoint");
  links.append(el("span", "按账号配置产品"));
  for (const account of state.Config.Accounts || []) {
    const link = el("a", account.ID + "（" + (account.Products || []).length + " 条策略）");
    link.href = "#collection/products/" + encodeURIComponent(account.ID);
    links.append(link);
  }
  if (!state.Config.Accounts?.length) {
    const add = el("a", "添加云账号");
    add.href = "#accounts/new";
    links.append(add);
  }
  panel.append(links);
}

function productPage(account, params) {
  const scope = params.get("product");
  const catalog = state.Catalogs[account.Provider];
  const product = scope && Object.hasOwn(catalog.Products, scope) && catalog.Products[scope];
  const mode = params.get("mode");
  const back = coverageURL(account.ID, params);
  if (params.has("provider") && params.get("provider") !== account.Provider) {
    panel.append(el("p", "该账号不属于所选厂商。"), taskLink("重新选择产品", coverageURL(null, params)));
    return;
  }
  const rule = (account.Products || []).find(rule => rule.Scope === scope);
  const outside = account.Scopes?.length && !account.Scopes.includes(scope);
  const title = scope ? (mode === "policy" ? "产品策略" : mode === "history" ? "历史补采" : "增量采集") : "批量产品策略";
  const h = header(title, "accounts");
  h.querySelector(".source").textContent = [account.ID, product?.Name, scope].filter(Boolean).join(" / ");
  h.append(scope ? taskLink("返回产品覆盖", back) : taskLink("返回采集策略", "#collection"));
  const invalid = (account.Scopes || []).filter(id => !Object.hasOwn(catalog.Products, id));
  if (invalid.length || (scope && (!product || outside))) {
    panel.append(el("p", invalid.length ? "账号范围包含已下架的产品：" + invalid.join("、") :
      product ? "此产品在账号采集范围外。" : "厂商目录中没有此产品。"),
      taskLink("编辑账号范围", "#accounts/edit/" + encodeURIComponent(account.ID)));
    return;
  }
  if (scope && mode !== "policy") {
    if (rule?.Disabled) {
      panel.append(el("p", "此产品已暂停采集。"), taskLink("编辑产品策略", taskURL(account.ID, scope, "policy", params)));
    } else {
      renderProductTask(account, scope, params);
    }
    return;
  }
  const form = el("form", undefined, "settings-form");
  const rules = productEditor(form, account, groupedProducts(account.Provider), () => account.Scopes?.length ? account.Scopes : null, scope);
  function persist(products) {
    save({
      Action: "update", ID: account.ID, Account: {...account, Products: products}, Credential: {Mode: "keep"},
    }, "accounts", {route: scope ? back : location.hash, message: (scope || account.ID) + " 的采集策略已生效。"});
  }
  const actions = el("div", undefined, "actions");
  actions.append(el("button", "保存产品策略", "primary"));
  if (scope && rule) actions.append(button("恢复继承设置", () => {
    if (confirm("移除 " + scope + " 的单独设置，并按账号和全局设置启用采集？")) {
      persist(account.Products.filter(item => item.Scope !== scope));
    }
  }, "quiet"));
  form.append(actions);
  form.onsubmit = event => {
    event.preventDefault();
    const updated = rules.read();
    if (!scope) { persist(updated); return; }
    const other = (account.Products || []).filter(item => item.Scope !== scope);
    const [r] = updated;
    const inherited = !r.Disabled && !r.Regions.length && !r.Metrics.length && !r.Statistics.length &&
      r.Interval === undefined && r.Delay === undefined && r.Lookback === undefined;
    persist(inherited ? other : [...other, r]);
  };
  panel.append(form);
}

"use strict";

function groupedProducts(provider) {
  const products = state.Catalogs[provider].Products;
  const entries = Object.entries(products).sort(([,a], [,b]) =>
    a.Group.localeCompare(b.Group, "zh-CN") || a.Name.localeCompare(b.Name, "zh-CN"));
  const groups = new Map();
  for (const [scope, product] of entries) {
    if (!groups.has(product.Group)) groups.set(product.Group, []);
    groups.get(product.Group).push([scope, product.Name]);
  }
  return groups;
}

function productRange(container, account, groups) {
  const initial = account.Scopes || [];
  const mode = field(container, "ScopeMode", "产品范围", initial.length ? "selected" : "all", {
    choices: [["all", "全部支持的产品"], ["selected", "仅采集选中产品"]],
    help: "采集器会查询所选范围内、账号有权访问的资源和指标。",
  });
  const picker = el("div", undefined, "wide scope-picker");
  const filter = field(picker, "ProductSearch", "查找产品", "", {type: "search", placeholder: "输入产品名称或标识"});
  const list = el("div", undefined, "scope-list");
  const counter = el("p", "", "help");
  counter.setAttribute("aria-live", "polite");
  const boxes = new Map();
  for (const [group, entries] of groups) {
    const section = el("fieldset");
    section.append(el("legend", group));
    for (const [scope, name] of entries) {
      const label = el("label");
      const checkbox = el("input");
      checkbox.type = "checkbox";
      checkbox.value = scope;
      checkbox.checked = initial.includes(scope);
      boxes.set(scope, checkbox);
      label.append(checkbox, el("span", name), el("code", scope));
      section.append(label);
    }
    list.append(section);
  }
  const empty = el("p", "没有匹配的产品", "help");
  picker.append(list, empty, counter);
  container.append(picker);
  const legacy = initial.filter(scope => !boxes.has(scope));
  if (legacy.length) container.append(el("p", "旧范围中有未收录的产品（" + legacy.join("、") + "）。请重新选择采集范围后保存。", "help wide"));
  const read = () => mode.value === "all" ? null :
    [...boxes.values()].filter(box => box.checked).map(box => box.value);
  function refresh() {
    const selected = read();
    picker.hidden = selected === null;
    mode.setCustomValidity(selected?.length === 0 ? "请至少选择一个产品" : "");
    counter.textContent = "已选 " + (selected?.length || 0) + " 个产品";
  }
  function search() {
    const term = filter.value.trim().toLowerCase();
    for (const section of list.children) {
      for (const label of section.querySelectorAll("label")) {
        label.hidden = !label.textContent.toLowerCase().includes(term);
      }
      section.hidden = !section.querySelector("label:not([hidden])");
    }
    empty.hidden = ![...list.children].every(section => section.hidden);
  }
  // Filtering the list doesn't change any saved setting.
  filter.oninput = event => { event.stopPropagation(); search(); };
  filter.onchange = event => event.stopPropagation();
  mode.onchange = list.onchange = refresh;
  refresh();
  search();
  return read;
}

function accountProductFields(form, providerGrid, account, editing) {
  const choices = Object.entries(state.Catalogs).map(([id, catalog]) => [id, catalog.Name]);
  let current = account.Provider || (choices.length === 1 ? choices[0][0] : "");
  const available = editing ? choices.filter(([id]) => id === current) : choices;
  if (!current) available.unshift(["", "请选择云厂商"]);
  const provider = field(providerGrid, "Provider", "云厂商", current, {choices: available, required: true});
  const host = el("div");
  form.append(host);
  let readRange;
  function draw(values) {
    host.replaceChildren();
    if (!current) {
      readRange = () => null;
      return;
    }
    const groups = groupedProducts(current);
    readRange = productRange(formGroup(host, "采集产品"), values, groups);
  }
  provider.onchange = () => {
    if (readRange() !== null && !confirm("切换厂商会清空已选产品，继续？")) {
      provider.value = current;
      return;
    }
    current = provider.value;
    draw({});
  };
  draw(account);
  return () => {
    if (!current) return null;
    const scopes = readRange() || [];
    const catalog = state.Catalogs[current].Products;
    const rules = account.Products || [];
    const missing = rules.filter(rule => !Object.hasOwn(catalog, rule.Scope));
    const excluded = rules.filter(rule => Object.hasOwn(catalog, rule.Scope) && !rule.Disabled && scopes.length && !scopes.includes(rule.Scope));
    const changes = [];
    if (excluded.length) changes.push("以下产品将暂停，已有策略参数会保留：" + excluded.map(r => r.Scope).join("、"));
    if (missing.length) changes.push("以下旧策略的产品已不在厂商目录中，将移除：" + missing.map(r => r.Scope).join("、"));
    if (changes.length && !confirm(changes.join("\n") + "\n确认保存账号范围？")) return null;
    const products = rules.filter(rule => !missing.includes(rule)).map(rule => excluded.includes(rule) ? {...rule, Disabled: true} : rule);
    return {Provider: current, Scopes: scopes, Products: products};
  };
}

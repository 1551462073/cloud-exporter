const assert = require("node:assert/strict");
const { chromium } = require(process.env.CLOUD_EXPORTER_PLAYWRIGHT);

async function checkCloudCoverage(page, base) {
  const queries = [];
  await page.route("**/api/settings", async route => {
    const response = await route.fetch();
    const state = await response.json();
    state.Catalogs.fixture = {Name:"测试厂商", Products:{TEST_VM:{Name:"测试主机", Group:"计算"}}};
    state.Catalogs.empty = {Name:"无账号厂商", Products:{EMPTY_DISK:{Name:"测试云盘", Group:"存储"}}};
    state.Config.Accounts.push({ID:"fixture-only", Provider:"fixture"});
    await route.fulfill({response, json:state});
  });
  await page.route("**/api/coverage?**", async route => {
    const params = new URL(route.request().url()).searchParams;
    const cloud = params.get("provider"), id = params.get("account");
    queries.push([cloud, id]);
    if (cloud === "fixture" && id === "fixture-only") {
      await route.fulfill({json:[{Scope:"TEST_VM", State:"samples", Targets:1, Checked:1}]});
    } else {
      await route.continue();
    }
  });
  await page.goto(base + "/#coverage?account=browser");
  const cloud = page.getByRole("combobox", {name:"云厂商", exact:true});
  const account = page.getByRole("combobox", {name:"云账号", exact:true});
  await page.waitForURL("**/#coverage?provider=baidu_bcm&account=browser");
  assert.equal(await cloud.inputValue(), "baidu_bcm");
  assert.ok(!(await account.locator("option").allTextContents()).includes("fixture-only"));
  await page.getByLabel("查找产品").fill("BCC");
  await cloud.selectOption("fixture");
  const vm = page.getByRole("row").filter({has:page.getByText("TEST_VM", {exact:true})});
  await vm.getByText("有样本", {exact:true}).waitFor();
  assert.deepEqual(await account.locator("option").allTextContents(), ["fixture-only"]);
  assert.equal(await page.getByText("BCE_BCC", {exact:true}).count(), 0);
  await page.getByLabel("查找产品").fill("TEST_VM");
  await vm.getByRole("link", {name:/编辑策略/}).click();
  await page.locator("#panel").getByRole("link", {name:"返回产品覆盖"}).click();
  await vm.waitFor();
  assert.equal(await cloud.inputValue(), "fixture");
  assert.equal(await page.getByLabel("查找产品").inputValue(), "TEST_VM");

  await cloud.selectOption("empty");
  await page.getByText("EMPTY_DISK", {exact:true}).waitFor();
  assert.equal(await account.count(), 0);
  assert.equal(await page.getByRole("button", {name:/立即采集/}).count(), 0);
  await page.getByRole("link", {name:"添加云账号"}).click();
  await page.getByRole("button", {name:"保存并查看产品覆盖"}).waitFor();
  assert.equal(await cloud.inputValue(), "empty");
  await page.locator("#panel").getByRole("link", {name:"返回产品覆盖"}).click();
  await page.getByText("EMPTY_DISK", {exact:true}).waitFor();
  await page.goto(base + "/#coverage?provider=fixture&account=browser");
  await page.getByText("测试厂商 下没有账号 browser。").waitFor();
  assert.ok(queries.some(([cloud]) => cloud === "fixture"));
  assert.ok(queries.every(([cloud, id]) =>
    (cloud === "baidu_bcm" && id === "browser") || (cloud === "fixture" && id === "fixture-only")));
}

async function run() {
  const browser = await chromium.launch({executablePath: process.env.CLOUD_EXPORTER_CHROME || undefined});
  try {
    const page = await browser.newPage({timezoneId: "Asia/Shanghai"});
    page.setDefaultTimeout(8000);
    const base = process.argv[2];
    const errors = [];
    const jobs = [];
    page.on("pageerror", err => errors.push(err.message));
    page.on("request", req => {
      if (/\/api\/(backfill|collect-product)$/.test(req.url())) jobs.push(req.postDataJSON());
    });
    const settings = async () => (await page.request.get(base + "/api/settings", {
      headers: {Authorization: "Bearer browser-fixture"}
    })).json();
    const currentAccount = async () => (await settings()).Config.Accounts.find(a => a.ID === "browser");
    const nav = name => page.getByRole("navigation").getByRole("link", {name, exact:true});
    const bcc = page.getByRole("row").filter({has:page.getByText("BCE_BCC", {exact:true})});
    const cdn = page.getByRole("row").filter({has:page.getByText("BCE_CDN", {exact:true})});
    const bar = page.getByRole("complementary", {name:"手动采集任务"});
    await page.goto(base + "/#accounts/new");
    await page.getByLabel("管理口令").fill("browser-fixture");
    await page.getByRole("button", {name:"进入控制台"}).click();
    const saveAccount = page.getByRole("button", {name:"保存并查看产品覆盖"});
    const advanced = page.getByText("高级设置", {exact:true});
    const provider = page.getByRole("combobox", {name:"云厂商", exact:true});
    for (const alias of ["baidu", "baidu-2"]) {
      await saveAccount.waitFor();
      assert.deepEqual(await page.locator("form.settings-form input:visible, form.settings-form select:visible")
        .evaluateAll(fields => fields.map(f => f.name)), ["Provider", "AccessKey", "SecretKey"]);
      assert.equal(await provider.inputValue(), "baidu_bcm");
      assert.equal(await provider.locator("option:checked").textContent(), "百度智能云 BCM");
      await page.getByLabel("Access Key", {exact:true}).fill("console-fixture-access");
      await saveAccount.click();
      assert.equal(await page.getByLabel("Secret Key", {exact:true}).evaluate(f => f.validity.valueMissing), true);
      await page.getByLabel("Secret Key", {exact:true}).fill("console-fixture-secret");
      await saveAccount.click();
      await page.waitForURL("**/#coverage?provider=baidu_bcm&account=" + alias);
      const saved = (await settings()).Config.Accounts.find(a => a.ID === alias);
      assert.equal(saved.Provider, "baidu_bcm");
      assert.deepEqual(saved.Regions, ["bj"]);
      assert.deepEqual(saved.Statistics, ["avg"]);
      assert.equal(saved.Scopes?.length || 0, 0);
      assert.equal(saved.Role, "");
      assert.ok(saved.CredentialFile);
      assert.ok(!JSON.stringify(saved).includes("console-fixture-"));
      await nav("云账号").click();
      await page.getByRole("button", {name:"添加账号", exact:true}).click();
    }
    // A second catalog must require an explicit choice and show its own products.
    await page.route("**/api/settings", async route => {
      const response = await route.fetch();
      const state = await response.json();
      state.Catalogs.fixture = {Name:"测试厂商", Products:{TEST_VM:{Name:"测试主机",Group:"计算"}}};
      await route.fulfill({response, json:state});
    }, {times:1});
    await page.reload();
    await provider.waitFor();
    assert.equal(await provider.inputValue(), "");
    assert.equal(await provider.evaluate(f => f.validity.valueMissing), true);
    await provider.selectOption("fixture");
    await advanced.click();
    await page.getByLabel("产品范围", {exact:true}).selectOption("selected");
    await page.getByRole("checkbox", {name:/TEST_VM$/}).check();
    assert.equal(await page.getByRole("checkbox", {name:/BCE_BCC$/}).count(), 0);
    page.once("dialog", d => d.accept());
    await provider.selectOption("baidu_bcm");
    assert.equal(await page.getByLabel("产品范围", {exact:true}).inputValue(), "all");
    await page.getByLabel("账号别名").fill("browser");
    await page.getByLabel("凭证来源").selectOption("env");
    await page.getByLabel("Access Key 变量名").fill("TEST_BCE_AK");
    await page.getByLabel("Secret Key 变量名").fill("TEST_BCE_SK");
    await page.getByLabel("临时令牌变量名").fill("TEST_BCE_TOKEN");
    await page.getByLabel("产品范围", {exact:true}).selectOption("selected");
    await page.getByRole("checkbox", {name:/BCE_BCC$/}).check();
    await page.getByRole("checkbox", {name:/BCE_CDN$/}).check();
    assert.equal(await page.getByRole("button", {name:"添加产品策略"}).count(), 0);
    await page.getByRole("button", {name:"保存并查看产品覆盖"}).click();
    await page.waitForURL("**/#coverage?provider=baidu_bcm&account=browser");
    await bcc.waitFor();
    assert.equal(await page.getByLabel("云账号", {exact:true}).inputValue(), "browser");

    // Store a different rule first, then exercise a revision conflict on BCC.
    await cdn.getByRole("link", {name:/编辑策略/}).click();
    await page.getByLabel("调度间隔（秒）").fill("321");
    await page.getByRole("button", {name:"保存产品策略"}).click();
    await cdn.waitFor();
    await page.getByLabel("查找产品").fill("BCC");
    await bcc.getByRole("link", {name:/编辑策略/}).click();
    await page.getByLabel("指标名").fill("Busy");
    const before = await settings();
    const concurrent = await page.request.post(base + "/api/settings", {headers:{Authorization:"Bearer browser-fixture"},
      data:{Revision:before.Revision, Section:"storage", Action:"update", Storage:{...before.Config.Storage, StageHours:before.Config.Storage.StageHours + 1}}});
    assert.equal(concurrent.status(), 200);
    await page.getByRole("button", {name:"保存产品策略"}).click();
    await page.getByRole("button", {name:"载入最新配置"}).waitFor();
    assert.equal(await page.getByLabel("指标名").inputValue(), "Busy");
    page.once("dialog", d => d.accept());
    await page.getByRole("button", {name:"载入最新配置"}).click();
    await page.waitForFunction(() => document.querySelector('[name$="Metrics"]')?.value === "");
    await page.getByLabel("指标名").fill("Busy");
    await page.getByRole("button", {name:"保存产品策略"}).click();
    await bcc.waitFor();
    assert.equal(await page.getByLabel("查找产品").inputValue(), "BCC");
    const account = await currentAccount();
    assert.deepEqual(account.Products.find(r => r.Scope === "BCE_BCC").Metrics, ["Busy"]);
    assert.equal(account.Products.find(r => r.Scope === "BCE_CDN").Interval, 321);
    assert.equal(account.SKEnv, "TEST_BCE_SK");

    // Navigation and saving a policy must never start a manual query.
    assert.equal(jobs.length, 0);
    await bcc.getByRole("button", {name:/立即采集/}).click();
    await bar.getByText(/增量采集完成/).waitFor();
    assert.deepEqual(jobs, [{Account:"browser", Product:"BCE_BCC"}]);
    await bcc.getByText("有样本", {exact:true}).waitFor();
    await bcc.getByRole("link", {name:/补采/}).click();
    const backfillURL = page.url();
    await page.getByRole("button", {name:"近 1 小时"}).click();
    const from = page.getByLabel("开始时间"), to = page.getByLabel("结束时间");
    await from.fill(await to.inputValue());
    await page.getByRole("button", {name:"开始补采"}).click();
    assert.equal(jobs.length, 1);
    assert.equal(await to.evaluate(input => input.validity.customError), true);
    await page.getByRole("button", {name:"近 1 小时"}).click();

    let release;
    const gate = new Promise(resolve => { release = resolve; });
    await page.route("**/api/backfill", async route => { await gate; await route.continue(); }, {times:1});
    const sent = page.waitForRequest("**/api/backfill");
    await page.getByRole("button", {name:"开始补采"}).click();
    await sent;
    assert.equal(await page.getByRole("button", {name:"开始补采"}).isDisabled(), true);
    await nav("监控输出").click();
    await page.getByRole("heading", {name:"最近收发记录"}).waitFor();
    await bar.getByRole("button", {name:"取消任务"}).waitFor();
    release();
    await bar.getByText(/补采完成。.*读取 [1-9]/).waitFor();
    assert.equal(jobs.length, 2);
    assert.equal(jobs[1].Product, "BCE_BCC");
    assert.equal(Date.parse(jobs[1].To) - Date.parse(jobs[1].From), 3600000);
    await bar.getByRole("link", {name:"查看收发记录"}).click();
    await page.waitForURL("**/#outputs?view=deliveries");
    await bar.getByRole("link", {name:"返回产品覆盖"}).click();
    await bcc.waitFor();
    assert.equal(await page.getByLabel("查找产品").inputValue(), "BCC");

    // Cancel after the server has started replying, while viewing another section.
    await bcc.getByRole("link", {name:/补采/}).click();
    await page.getByRole("button", {name:"近 24 小时"}).click();
    const previousFrom = await from.inputValue();
    await page.setExtraHTTPHeaders({"X-Test-Wait":"cancel"});
    const accepted = page.waitForResponse("**/api/backfill");
    await page.getByRole("button", {name:"开始补采"}).click();
    await accepted;
    await nav("云账号").click();
    await page.getByRole("heading", {name:"采集账号"}).waitFor();
    await bar.getByRole("button", {name:"取消任务"}).click();
    await bar.getByText(/已取消请求/).waitFor();
    await page.setExtraHTTPHeaders({});
    await bar.getByRole("link", {name:"重新检查"}).click();
    await from.waitFor();
    assert.equal(await from.inputValue(), previousFrom);
    assert.equal(jobs.length, 3);
    await page.locator("#panel").getByRole("link", {name:"返回产品覆盖"}).click();

    // A stale link for a paused product must not expose execution.
    await bcc.getByRole("link", {name:/编辑策略/}).click();
    await page.getByLabel("采集状态", {exact:true}).selectOption("off");
    await page.getByRole("button", {name:"保存产品策略"}).click();
    await bcc.getByText("策略已暂停").waitFor();
    assert.equal(await bcc.getByRole("button").count(), 0);
    await page.goto(backfillURL);
    await page.getByText("此产品已暂停采集。").waitFor();
    assert.equal(await page.getByRole("button", {name:"开始补采"}).count(), 0);
    assert.equal(jobs.length, 3);

    // Scope changes explicitly confirm the impact on other products and preserve
    // their settings if the operator restores the scope later.
    await nav("云账号").click();
    await page.getByRole("row").filter({has: page.getByText("browser", {exact:true})}).getByRole("button", {name:"编辑", exact:true}).click();
    await page.getByRole("checkbox", {name:/BCE_CDN$/}).uncheck();
    const submit = page.getByRole("button", {name:"保存并应用"});
    let warning = "";
    page.once("dialog", async d => { warning = d.message(); await d.dismiss(); });
    await submit.click();
    assert.match(warning, /BCE_CDN/);
    assert.equal((await currentAccount()).Products.find(r => r.Scope === "BCE_CDN").Disabled, false);
    page.once("dialog", d => d.accept());
    await submit.click();
    await page.waitForURL("**/#accounts");
    const narrowed = await currentAccount();
    assert.deepEqual(narrowed.Scopes, ["BCE_BCC"]);
    assert.equal(narrowed.Products.find(r => r.Scope === "BCE_CDN").Disabled, true);
    assert.equal(narrowed.Products.find(r => r.Scope === "BCE_CDN").Interval, 321);
    await checkCloudCoverage(page, base);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
}
run().catch(err => { console.error(err); process.exitCode = 1; });

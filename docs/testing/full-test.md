# 百度 BCM 全量测试验收

## 2026-11-25 提测记录

| 验证对象 | 环境与结果 |
| --- | --- |
| Go 工程 | mise、Go 1.26.11、darwin/arm64。构建、两个示例配置检查和 `go vet ./...` 通过。全仓随机顺序竞态测试通过 46 个顶层用例及 4 个子用例。两项真实百度账号用例单独启用 |
| Linux 启动 | 在本地 Linux ARM64 容器中用非 root 用户启动，SQLite 初始化、`/healthz`、`/metrics`、控制台首页和 SIGTERM 正常退出通过 |
| 固定产品目录 | 用模拟 BCM 响应让全部 59 个产品返回同名指标和相同资源 ID。59 个产品各自保有独立序列，每条序列都能从抓取、推送清单追溯至对应 HTTP 200 时序响应 |
| 持久化 | SQLite、本机一次性 MySQL 8.4 和 PostgreSQL 16 实例通过。覆盖已写入样本和队列的旧库升级、重复观测、延迟重放、重启后恢复、投递和到期清理 |
| Prometheus | 本机 Prometheus 3.16.0 实例通过。PromQL 分别检出拉取和 Remote Write 各 102 条序列。打开接收端乱序窗口和采集器历史投递后，还查到一天前的补采样本及其原始时间戳 |
| Web | Chrome 验证固定产品选择、产品策略保存与重开、补采区间校验、UTC 请求、失败反馈、目的端历史投递设置和窄屏布局。另验证双页面配置冲突、编辑保留凭证、抓取审计、退出登录，以及按账号查询覆盖。可重复的浏览器用例验证新账号进入自己的产品覆盖、行内增量只发一次请求、策略保存保留其他产品和原筛选、补采跨栏目完成、取消传达至服务端、重试保留区间和缩小账号范围前确认 |
| 真实云账号 | 本地未配置测试账号。本轮尚无真实 BCM 资源覆盖率、账号配额、长时间运行和目标环境容量结论 |

本轮回归覆盖了三个容易在真实数据量下出现的问题。采集器会识别跨多页循环返回的曲线，保留异常响应并停止该窗口。补采或重放遇到更新的同值观测时，会保留原始样本来源并阻止旧值再次入队。采集器停机时间超过云端保留期时，恢复采集从仍可查询的范围开始。互斥的 CLI 操作和已取消的队列刷新会返回错误。

## 复测本地链路

准备专用、空的 MySQL 和 PostgreSQL 测试库，把两个 DSN 分别放入 `CLOUD_EXPORTER_TEST_MYSQL_DSN`、`CLOUD_EXPORTER_TEST_POSTGRES_DSN`。端到端用例会建表、模拟旧库结构并清理数据。把本机 Prometheus 可执行文件的绝对路径放入 `PROMETHEUS_BINARY`。

```sh
mise run build
mise exec -- go vet ./...
mise run test-full-local
```

`test-full-local` 会检查这三个输入是否齐全，再启动竞态测试。实际部署使用业务旧库时，新版首次打开数据库会把表结构从 v1 升至 v2，运行用户需有 ALTER 权限。建议用旧库副本演练升级。新列记录升级后收到的同值观测，既有样本继续保留原始请求 ID。

### 单独复测控制台操作

将 `CLOUD_EXPORTER_PLAYWRIGHT` 设为本机 Node.js 可加载的 Playwright 模块路径。使用 Playwright 配套的 Chromium 时可省略 `CLOUD_EXPORTER_CHROME`，使用已安装的 Chrome 时把它设为浏览器可执行文件的绝对路径。

```sh
mise exec -- go test -race -count=1 -run '^TestConsoleOperatorWorkflow$' -v ./tests/integration
```

用例启动临时管理端和 SQLite，浏览器通过实际管理 API 创建账号、保存策略并执行任务。BCM 响应来自测试夹具。未提供 Playwright 时，该用例会标记为跳过。

## 在测试环境验收真实账号

1. 通过环境变量 `BCE_ACCESS_KEY_ID`、`BCE_SECRET_ACCESS_KEY` 或 `BCM_LIVE_CREDENTIAL_FILE` 注入 BCM 只读凭证。使用临时 AK/SK 时，同时设置 `BCE_SESSION_TOKEN`。验收程序使用独立的临时 SQLite 数据库。
2. 从资源清单确认测试账号的实际地域和有近期监控数据的产品。以下示例假设北京地区有 BCC 资源。多个地域或产品标识用逗号分隔。预期产品只用于断言，采集仍遍历整个账号可见目录与内置目录的交集。

```sh
BCM_LIVE_CATALOG=1 BCM_LIVE_REGIONS=bj BCM_LIVE_EXPECT_SCOPES=BCE_BCC \
  mise exec -- go test ./tests/integration -run '^TestBaiduLiveCatalog$' -count=1 -timeout=60m -v
```

3. 输出逐产品列出已归档样本数、资源目录和采集状态。每个预期产品都须有可追溯到成功 API 请求的样本。采集或发现出错会使命令失败，同时保留本轮已取得的覆盖统计。目录未出现、目录为空、窗口无数据、权限拒绝需分别记录。按测试资源清单核对这些结果，再确认各地域、指标及维度。
4. 用有数据的代表指标分别验收实时与补采。先运行下面的命令，再设置 `BCM_LIVE_FROM` 和 `BCM_LIVE_TO` 后重跑。两个时间均使用带时区的 RFC3339，区间左闭右开。将资源、维度、周期、统计方法、时间戳和值与 BCM 控制台同窗核对。

```sh
BCM_LIVE_TEST=1 BCM_LIVE_PRODUCT=BCE_BCC BCM_LIVE_REGION=bj BCM_LIVE_METRIC=CPUUsage \
  mise exec -- go test ./tests/integration -run '^TestBaiduLiveProduct$' -count=1 -v
```

5. 在目标采集器控制台保存测试账号和 Prometheus 目的端。用目标 Prometheus 的 PromQL 查 `cloud_metric_value{scope="BCE_BCC"}`，并在「监控输出」核对抓取或推送确认记录。验收历史推送时对照原始时间戳查询，并使接收端的乱序窗口覆盖所补区间。
6. 用预期的产品数、账号数与采集周期保持运行，记录每轮完成时间、429、失败目标、未确认队列深度和磁盘增长量。按目标机磁盘实测读写尾延迟。[磁盘与延迟评估](../performance/storage-latency.md)

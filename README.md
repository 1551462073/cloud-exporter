# cloud-exporter

用 Go 从百度智能云 BCM 发现产品、资源类型和指标。每次云 API 调用先归档，再将原始响应转换为带云端时间戳的标准样本。自建 Prometheus 可以抓取最新快照，也可以通过 Remote Write 接收采到的历史点。两种输出均能追溯到本地样本及来源请求。设计与参考源码见 [MVP 方案](docs/mvp-proposal.md)。

## 项目目录

| 目录 | 放什么 |
| --- | --- |
| `cmd/cloud-exporter/` | 命令行入口与信号处理 |
| `configs/`、`docs/` | 分发的配置示例与设计文档 |
| `internal/app/` | 注册适配器，编排采集、投递、HTTP 服务及热重载 |
| `internal/providers/<厂商>/` | 每个厂商一个包。百度的目录发现、分页采集、转换、签名和凭证管理在 `baidu/` |
| `internal/outputs/<监控系统>/` | 每个输出系统一个包。`prometheus/` 实现抓取格式、标签映射和 Remote Write |
| `internal/storage/sqlstore/` | 表结构、事务、压缩后的归档读写、断点和保留期清理。`requests.go` 管云 API 记录，`samples.go` 管标准样本，`deliveries.go` 和 `snapshot.go` 管推送与抓取记录 |
| `internal/webui/` | 本机管理 API、访问控制与嵌入二进制的页面资源 |
| `internal/metric/`、`internal/config/` | 跨厂商的采集目标和样本模型，以及 TOML 配置和凭证文件引用 |
| `internal/codec/`、`internal/transport/` | 正文编码、压缩和 HTTP 客户端的通用规则 |
| `tests/integration/`、`tests/fixtures/` | 跨包及真实 Prometheus 测试、可复用的模拟 BCM。包内测试随实现就近放置 |

构建产物在 `bin/`，运行数据默认在 `data/`。三类持久数据共用所选数据库。样本、转换完成标记和待发送记录在同一事务中提交。

## 通过 Web 启动和配置

在 Linux 或 macOS 上执行以下命令。首次运行会创建本地数据库和独立管理口令，直接进入待配置状态。

```sh
mise install
mise run build
./bin/cloud-exporter
```

1. 在浏览器打开 [本机管理页](http://127.0.0.1:9109/)。另开终端运行 `cat data/bcm.sqlite3.web/access-token`，把口令粘贴到登录页。自定义数据库路径时，启动日志会给出实际口令文件位置。
2. 从「运行概览」点「添加云账号」。第一项「云厂商」列出已接入的厂商，当前自动选中「百度智能云 BCM」。填写该账号的 Access Key 和 Secret Key，点「保存并查看产品覆盖」。账号自动命名为 `baidu`，已有同名账号时使用 `baidu-2` 等可用别名。默认地域为北京 `bj`，产品范围为全部支持的产品。资源在其他地域或只想先验证 BCC 时，可在保存前展开「高级设置」调整地域或产品范围。临时凭证的 Session Token、STS 角色、环境变量和凭证文件也在高级设置里。
3. 在「产品覆盖」先选云厂商，再选该厂商的账号。按产品名、标识或分类搜索，即可核对该账号的增量采集结果。尚未添加账号的厂商也能单独浏览产品目录，或从这里接入该厂商的账号。选择「需排查」会优先定位权限拒绝、检查失败和目录缺少产品的记录。点行内「立即采集」会查询该行产品。点「补采」可选择历史区间，点「策略」可单独调整该产品。
4. 打开「监控输出」。抓取模式可直接使用页面按监听地址生成的 Prometheus 任务配置，默认指标端点为 [本机 /metrics](http://127.0.0.1:9108/metrics)。需要主动推送时，添加 Remote Write 目的端。下方最近 12 条收发记录显示每次抓取或推送的时间、对端、样本数和结果。普通浏览器访问也会产生抓取记录，Prometheus 的实际接入状态可在其 Targets 页面核对。
5. 日常巡检时，在「运行概览」查看最近一轮采集结果。页面每五秒刷新，区分没有匹配目标、已追平采集窗口、查询后无样本、已有样本和采集出错。部分目标失败时仍显示已解析的样本数，并标出首个错误的阶段及相关账号。日常调度和限流在「采集策略」调整，保留期、压缩及容量在「存储设置」调整。

管理端口和指标端口独立。远程运维可以通过 SSH 转发管理端口，例如 `ssh -L 9109:127.0.0.1:9109 user@host`。

在「运行概览」点击「刷新状态」，可查看最近一次成功采集时间、最近 100 次 API 请求中仍保留的响应正文压缩前后大小，以及当前进程最近一个成功处理的指标页。该页分别显示归档读取、解包、解析与标准化、数据库事务写入耗时。归档读取包含等待连接、查询正文和解析元数据。事务写入包含等待可用连接、更新最新值、写入发送队列及提交事务。远程接收端确认时间可在收发审计中查询。

**配置持久化。** Web 设置保存在当前数据库的 `web_settings` 表，保存后立即应用，重启后继续有效。浏览器按修订号提交，两个标签页同时编辑时会提示后提交的一方重新载入。账号、采集、存储、输出分别继承默认值或 TOML 值，每个分类均可单独恢复。

**凭证。** 可以在页面直接录入、选择环境变量引用，或指定权限为 `0600` 的挂载文件。直接录入的 AK/SK、临时 Token 或推送令牌使用本机权限 `0600` 的独立文件保存，内容为明文，页面和配置表只保留引用。默认目录是 `data/bcm.sqlite3.web/secrets/`。备份含 Web 配置的部署时，应同时备份数据库和它旁边的 `.web/` 目录，并保护备份访问权限。恢复时应保持凭证引用路径一致。基础凭证可搭配 `账号ID/角色名` 使用百度 STS。

**可选的启动文件。** 默认查找当前目录下的 `config.toml`，文件可以省略。需要变更指标监听地址或数据库位置时，只填所需项目即可。数据库和凭证的相对路径以启动文件所在目录为基准。旧的完整 TOML 仍可通过 `--config` 加载。[最简启动示例](configs/config.example.toml) · [完整 TOML 示例](configs/config.full.example.toml)

```toml
listen = "127.0.0.1:9108"

[storage]
path = "data/bcm.sqlite3"
```

管理页默认仅监听回环 IP。可通过 `--admin-listen 127.0.0.1:19109` 更换端口，或通过 `--admin-listen=""` 关闭管理页。管理口令在当前浏览器标签页的会话中使用，退出即清除。监听地址与数据库路径变更需重启。

```sh
# 单独校验可选 TOML 文件
./bin/cloud-exporter --config configs/config.example.toml --check-config

# 停止正在运行的同库进程后，使用已保存的账号进行单轮采集
./bin/cloud-exporter --once

# 使用同一份配置与数据库，只查询账号 baidu 的 BCC 产品并打印本轮结果
./bin/cloud-exporter --once --account baidu --product BCE_BCC
```

## 补采百度云历史指标

在 **产品覆盖** 选择云厂商和账号，找到已启用的产品，点击该行「补采」，输入开始、结束时间并点击「开始补采」。页面按浏览器时区显示，查询统一转换为 UTC，包含开始时刻、排除结束时刻。结果显示匹配目标、完成窗口、空窗口和读取样本数。补采使用账号当前保存的地域、指标和统计方式，并在每个历史窗口查询资源维度。

百度 BCM 云产品监控提供近 **40 天**的原始数据。v3 时序接口一次可查最多 **31 天**，每条曲线最多 **1440 个点**，每页最多 **100 条曲线**。采集器按指标原生周期自动拆窗、翻页，实际可补到的点取决于资源当时是否上报以及账号读取权限。本地标准样本默认保留 30 天。要补第 31～40 天的数据，请先在「存储设置」中延长标准样本保留期。[百度 BCM 产品说明](https://cloud.baidu.com/product/bcm.html) · [时序查询接口](https://cloud.baidu.com/doc/BCM/s/1mqudltwn)

补采可与实时采集同时运行，共享账号 API 限流。每次只运行一个手动补采，实时游标独立。同一标签页内切换栏目时任务会继续，页顶显示任务状态和结果，也能取消任务。刷新、关闭标签页、退出登录或重载配置会中断进行中的请求，已完成页保存在数据库中，重试同一区间会对相同时间戳和数值去重。云端修订的数值以新版本入库。结果中的样本数统计本轮读到的点，重试时也会计数。

自建 Prometheus 的 `/metrics` 抓取提供最新快照。要向已有序列补写更早的缺失点，在接收端设置 `storage.tsdb.out_of_order_time_window` 覆盖所需区间，然后在采集器「监控输出」编辑目的端，将「历史补采投递」切换为「允许补写较早的缺失时间点」，保存后再开始补采。默认顺序模式下，早于发送进度的样本留在本地并记录审计。开启后新补入的历史点使用独立的持久发送队列，接收端拒绝的历史批次可在修正接收设置后重试。停用选项会暂停这个历史队列。重复补采已入库的相同值不会重新创建发送记录。[Prometheus TSDB 配置](https://prometheus.io/docs/prometheus/latest/configuration/configuration/#tsdb)

使用命令行时，可在同库服务停止后运行一次指定区间的补采。将示例时间替换为保留期内的实际区间。同样的操作可在运行中的本机管理 API 上通过已认证的 `POST /api/backfill` 完成，请求字段为 `Account`、`Product`、`From`、`To`，时间使用带时区的 RFC3339 格式。

```sh
./bin/cloud-exporter --once --account baidu --product BCE_BCC \
  --from '2026-11-23T08:00:00+08:00' --to '2026-11-23T10:00:00+08:00'
```

## 按账号和产品配置采集

每个厂商适配器随版本发布固定产品目录。百度 BCM 当前内置 59 个不同的产品标识（`scope`），同一标识对应的官方名称合并展示。新建账号时就能按分类、名称或标识选产品。选择「全部支持的产品」时，采集器处理内置目录与 BCM 实时返回目录的交集，再按账号权限、地域和资源动态发现指标。[百度监控对象类型列表](https://cloud.baidu.com/doc/BCM/s/Ulucfgod5) · [资源目录 API（含 API 网关）](https://cloud.baidu.com/doc/BCM/s/Hmta1hzqn)

在「产品覆盖」找到产品，点击行内「策略」。保存后返回原账号和筛选结果。需要批量编辑时，在「采集策略」选择账号。账号表单管理凭证、地域与产品范围，缩小范围前会列出需要暂停的单独策略。每个账号的同一产品可保存一条策略，独立设置地域、统计方式、指标名、调度间隔、数据延迟和回看窗口，或暂停采集。保存后热更新。

服务运行中可在同一页的「单个产品采集」选择已启用的产品，点击「立即采集」。采集器会向 BCM 刷新该产品的资源类型和指标目录，按实际指标要求查询资源维度、分页读取时序数据，并沿用正常采集的归档、标准样本及输出队列。查看返回的目标数、查询数及样本数即可区分目录为空、游标已追平、本窗口无数据和读取成功。云端拒绝时，页面显示可用的操作名、HTTP 状态、业务码与请求 ID。正在执行另一轮采集时，页面会提示稍后重试。命令行的 `--once` 在采集成功后也会处理库中已就绪的推送批次。

产品目录也可通过本机已认证的 `GET /api/products?provider=baidu_bcm` 读取。Web 与 TOML 都按厂商校验产品标识。旧版 Web 设置里的未收录标识会保留供修正，采集器跳过它们；在账号编辑页重新勾选范围、替换或移除旧策略即可。启动文件中的未收录标识需直接修改文件。

例如将一个账号的 `BCE_BCC` 设为每 30 秒调度，只采集 `CPUUsage`，其他产品仍沿用全局调度间隔。BCM 查询保留指标原生周期，多次调度到同一已完成窗口会跳过重复请求。地域型产品继承账号地域，单独填写可覆盖。目录指定固定地域或 `global` 的产品按目录查询。账号的产品白名单仍限定可启用的范围。凭证、账号 QPS、工作线程和数据库保留期由上层统一管理。

使用 TOML 时，下面的子表放在对应的 `[[accounts]]` 后面。已有账号可以继续使用原有配置。

```toml
[[accounts.products]]
scope = "BCE_BCC"
metrics = ["CPUUsage"]
statistics = ["avg", "max"]
regions = ["bj"]
interval = 30
delay = 120
lookback = 300
```

## 使用 MySQL 或 PostgreSQL 存储

默认使用 SQLite，首次启动无需配置。也可为一个采集器准备一个空的 MySQL 数据库（InnoDB）或 PostgreSQL 数据库中的专用空 schema。运行用户需要在该库或 schema 中创建表、索引并读写数据，升级 v1 库到 v2 时还需有 ALTER 权限。程序初始化表结构并持有数据库会话锁，一个库同时由一个采集器写入。

可以通过启动环境选择后端，无需 TOML。令 `CLOUD_EXPORTER_DB_DRIVER` 取 `mysql` 或 `postgres`，并由部署系统将对应 DSN 注入 `CLOUD_EXPORTER_DB_DSN`。也可以用下面的两行配置引用一个仅运行用户可读的凭证文件。

```toml
[database]
driver = "postgres"
dsn_file = "/run/secrets/cloud-exporter-db"
```

| 后端 | DSN 文件内容格式（示意） |
| --- | --- |
| MySQL | `exporter:PASSWORD@tcp(db.example.com:3306)/cloud_exporter?tls=true&timeout=5s` |
| PostgreSQL | `postgres://exporter:PASSWORD@db.example.com:5432/cloud_exporter?sslmode=verify-full` |

启动时选择的库保存 API 归档、样本、收发审计、游标、待发送队列及 Web 配置。账号凭证和本机管理口令仍在本机私有目录，默认是 `data/bcm.sqlite3.web/`。在「存储设置」可查看当前后端并调整保留期、压缩和容量阈值。切换后端需重启，切换到空库会从空配置及空游标开始。已有库的历史数据和待投递批次需要单独迁移。

可使用空的临时数据库复测。将测试 DSN 分别注入 `CLOUD_EXPORTER_TEST_MYSQL_DSN` 和 `CLOUD_EXPORTER_TEST_POSTGRES_DSN`，运行 `mise exec -- go test -race ./internal/app -run TestServerStoragePipeline -count=1 -v`。测试会在指定库中写入模拟数据，并执行到期清理。MySQL 部署的 `max_allowed_packet` 需要容纳最大单条归档。

服务器数据库的容量读数来自 PostgreSQL 表和索引占用量或 MySQL 表统计。删除过期行后，数据库可复用已分配空间，容量读数可能延后下降。文末的延迟实测使用本机 SQLite；远程数据库还受网络和服务端刷盘策略影响。

## 接入自建 Prometheus

**抓取最新值。** 同机部署时，将以下内容加入 Prometheus 配置。跨主机访问时，按部署网络设置 exporter 地址及有认证的 TLS 入口。每次抓取从当前存储后端读取已采集的快照。

```yaml
scrape_configs:
  - job_name: cloud-exporter
    scrape_interval: 30s
    static_configs:
      - targets: ["127.0.0.1:9108"]
```

```promql
count by (account, scope) (cloud_metric_value)
cloud_metric_value{scope="BCE_BCC", metric="CPUUsage", statistic="avg"}
time() - cloud_metric_sample_timestamp_seconds{scope="BCE_BCC"}
```

快照使用 Prometheus 抓取时间，辅助指标给出云端采样时间。超过 `max(stale, 2 × 原生周期 + delay)` 秒的序列退出快照。维度保留大小写，映射为 `dim_` 前缀的标签，如 `dim_InstanceId`。维度名中的特殊字节编码为下划线加两位十六进制数。本地保存厂商原始维度名。数值和单位均沿用 BCM。

**主动发送历史点。** 自建 Prometheus 加启动参数 `--web.enable-remote-write-receiver`，在 Web 的「监控输出」中添加接收地址和认证，或使用以下等价 TOML。每个目的端有独立持久队列。远程地址使用 HTTPS，本机测试也支持回环 HTTP。同一个 Prometheus 实例通常选择其中一种接入方式。[Prometheus 接收端](https://prometheus.io/docs/prometheus/latest/querying/api/#remote-write-receiver)

```toml
[[outputs]]
id = "primary"
type = "prometheus_remote_write"
url = "https://prom.example.com/api/v1/write"
token_file = "/run/secrets/prom-token" # 接收端需要 Bearer 认证时设置
```

接收端返回 2xx 后确认。网络故障、429 和 5xx 自动退避重试，其他拒绝保留为阻塞批次。重试使用相同的 Snappy/Protobuf 字节及原始时间戳。已经发送过的时间点出现迟到值或修订时，该版本留在本地并写入审计。接收成功但响应丢失可能产生重复投递。

## 落盘、压缩和保留期

| 数据 | 本地表示 | 默认保留 |
| --- | --- | --- |
| 云 API 请求 | `requests` 记录每页和每次重试的参数、脱敏响应、请求 ID、状态与耗时。STS 仅存元数据 | 正文从请求开始计 7 天，来源元信息保留至关联样本和转换记录释放 |
| 标准样本 | `series` 只存一份维度及标签，`samples` 按云端毫秒时间保存数值和修订，附来源请求 ID | 按云端采样时间 30 天。发送队列或收发审计仍引用的样本继续保留 |
| 抓取与发送审计 | `deliveries` 记录每次尝试，`manifests` 按内容共享样本清单，`manifest_samples` 可反查具体版本 | 从尝试开始计 30 天，未确认批次的审计继续保留 |
| 转换和发送中间态 | `stage` 标记原始页的处理状态，`batches` 保留冻结后的发送字节 | 转换完成标记和已确认批次正文再保留 24 小时。待转换、转换失败、待发送或被接收端拒绝的工作保留至处理完成 |

请求正文、响应正文和快照清单达到 `compress_bytes`（默认 512 字节）才尝试 gzip，压缩有收益才存压缩结果。非 JSON 错误页只存占位说明，业务响应单次读取上限为 64 MiB，超限时登记失败。标准样本按数值列存储，可直接用 SQL 查询。Remote Write 批次沿用传输用的 Snappy 编码。

启动时及运行中每分钟清理过期记录、回收 SQLite 空闲页并尝试截断 WAL。新采集请求在达到 `max_mib`（默认 4096 MiB）时暂停；发送、清理和抓取仍可运行，容量下降后自动恢复。该值是采集暂停阈值，磁盘仍需留出在途写入、审计和 WAL 的空间。保留期可热更新，缩短后在下一次清理时生效。备份运行中的 SQLite 应使用 SQLite 在线备份接口或 `.backup`。

## 动态更新配置

Web 保存后立即应用。使用 TOML 时，每两秒检测文件内容变化，也可向进程发送 `SIGHUP`。支持原子替换文件。已在 Web 保存的分类优先于 TOML，恢复该分类后重新继承文件值。采集范围、账号、统计方式、频率、并发与限流、保留期、压缩阈值、容量阈值和输出目的端均可在线更新。校验成功后切换整份配置，旧采集轮次取消并从持久进度继续。无效配置保留上一版并记录原因。监听地址和数据库路径需要重启。

- 凭证挂载文件在使用时重读，适合在线轮换。进程环境由启动程序注入，修改外部 shell 的环境需要重启进程才生效。热更新使用新的凭证引用前先验证其可读性。
- 新增输出从后续新写入的样本开始。删除目的端或修改其 URL 会暂停旧队列。恢复原 `id`、`type` 和 URL 后可续发。新目的端使用独立队列，积压可通过 `queue.route` 检查。
- 缩小采集范围后，该目标停止采新点。已有样本按保留期保存，先前的最新值会在超出时效阈值后退出抓取快照。

## 排查与验证

2026-11-24 在同一块 Apple 内置 SSD 上复测了文件 I/O 和采集器。磁盘型号、4 KiB 随机读写、同步等待、SQLite 批次提交、Prometheus 抓取的 P95/P99 及换盘复测命令，见[磁盘性能与延迟评估](docs/performance/storage-latency.md)。

### 本地处理性能

Apple M4、Go 1.26.11、单核基准，取五轮 Go benchmark 每轮操作平均耗时的中位数。同一合成 BCM 时间序列每页包含 100 个不同时间戳、一个统计值和一个发送目的端，SQLite 使用临时磁盘数据库和项目默认 WAL 设置。

| 操作 | 优化前 | 优化后 |
| --- | ---: | ---: |
| 100 点响应 gzip 压缩 | 86.4 µs/页 | 11.9 µs/页 |
| BCM JSON 解析与标准化 | 149.6 µs/页 | 59.2 µs/页 |
| 读取已归档页、解包、标准化并事务入队 | 4.81 ms/页 | 872 µs/页 |

这份 4,002 字节响应压缩后为 755 字节。低于默认 512 字节门槛的 16 字节输入直接返回，约 1.8 ns/次、零分配。另测从已脱敏的请求及响应归档到事务入队的完整本地处理，五轮均值在 0.989–1.030 ms/页之间。云 API 请求、限流、网络传输和 Prometheus 接收端确认单独计时。工作负载、序列数量、并发和磁盘会影响实际延迟。可以在部署机器上复测。

```sh
mise exec -- go test ./tests/integration -run '^$' -bench BenchmarkPipeline -benchmem -benchtime=300ms -count=5 -cpu=1
```

### 本地读取性能

在同一台 Apple M4 上，每条合成 BCM 序列写入 100 个历史点后，以单个客户端轮流读取。下表为热缓存下五轮平均耗时的中位数。单点和历史查询直接读取 SQLite 的时间戳与数值。归档读取按请求 ID 取出 gzip 正文并还原 4,002 字节 JSON。审计查询按一次抓取 ID 返回每个样本和来源请求的 ID 及 HTTP 状态。

| 读取操作 | 100 条序列，1 万点 | 1,000 条序列，10 万点 |
| --- | ---: | ---: |
| 按序列 ID 查一个最新点 | 7.1 µs | 7.3 µs |
| 同一序列连续读 100 个点 | 32.1 µs | 34.6 µs |
| 取出并解压一个 100 点归档页 | 15.5 µs | 15.9 µs |
| 追溯一次抓取的全部样本 | 71.7 µs | 1.40 ms |
| 本机 HTTP 完整抓取 `/metrics` | 424 µs | 3.79 ms |
| 完整抓取的 P95（五轮中位数） | 696 µs | 4.57 ms |

抓取计时从客户端发出请求到读完整个响应。测试使用真实 HTTP 回环连接、已预热的快照清单和启用审计的服务，每次抓取每条序列的最新值及云端采样时间。部署时的磁盘冷读、与采集写入争用连接、首次生成清单及跨主机网络都会影响延迟。

```sh
mise exec -- go test ./tests/integration -run '^$' -bench '^BenchmarkRead$' -benchmem -benchtime=300ms -count=5 -cpu=1
```

### 服务和数据核对

`GET /healthz` 检查 HTTP 存活。通过 `/metrics` 查看 `cloud_exporter_last_success_timestamp_seconds`、`cloud_exporter_last_run_errors`、`cloud_exporter_pending_samples`、`cloud_exporter_blocked_batches`、`cloud_exporter_unconverted_pages`、`cloud_exporter_config_reload_errors_total` 和 `cloud_exporter_storage_bytes`。容量软上限由 `cloud_exporter_storage_limit_bytes` 给出。抓取响应头 `X-Snapshot-Id` 对应本地投递记录。

用 `sqlite3 -readonly data/bcm.sqlite3` 可检查账号的实际覆盖及一笔收发对应的来源。第二条查询中的数字替换为所查的收发 ID。

```sql
SELECT json_extract(catalog, '$.Scope') AS scope, state, count(*) AS targets
FROM coverage WHERE json_extract(catalog, '$.Name') != ''
GROUP BY scope, state ORDER BY scope, state;

SELECT d.id AS delivery_id, s.id AS sample_id, s.ts, s.value,
       r.id AS attempt_id, r.action, r.request_id, r.http
FROM deliveries d JOIN manifest_samples m ON m.manifest = d.manifest
JOIN samples s ON s.id = m.sample JOIN requests r ON r.id = s.origin
WHERE d.id = 1;

SELECT id, route, state, tries FROM batches WHERE state != 'acked';
```

停止守护进程后，`--replay 请求ID` 可从留存的数据响应重放转换，`--retry-batch 批次ID` 可解除拒绝批次的阻塞。重启守护进程后恢复发送。

```sh
mise run test
mise exec -- go vet ./...
# 本地已有 Prometheus 二进制时，额外运行真实抓取、Remote Write、PromQL 和热重载测试
PROMETHEUS_BINARY=/path/to/prometheus mise exec -- go test -race ./... -count=1
```

BCM 测试使用可重复的接口响应，覆盖全局产品、多维资源及曲线分页。实际接入账号后，应从覆盖表选有数据的产品，按同一地域、维度、时间、周期和统计方式与 BCM 控制台核对。测试用第二个数据源和目的端走同一存储与投递流程，新增厂商实现 [Source](internal/providers/source.go)，新增推送协议实现 [Sender](internal/outputs/sender.go)，然后在[应用注册处](internal/app/adapters.go)接入。

真实账号验收使用独立的临时 SQLite 库。先通过已有环境变量 `BCE_ACCESS_KEY_ID`、`BCE_SECRET_ACCESS_KEY`（临时凭证加 `BCE_SESSION_TOKEN`）或 `BCM_LIVE_CREDENTIAL_FILE` 注入只读凭证。选择账号中近期有数据的产品、地域与指标，再运行：

```sh
BCM_LIVE_TEST=1 BCM_LIVE_PRODUCT=BCE_BCC BCM_LIVE_REGION=bj BCM_LIVE_METRIC=CPUUsage \
  mise exec -- go test ./tests/integration -run '^TestBaiduLiveProduct$' -count=1 -v
```

此项验收要求取得至少一个云端数据点，检查它关联的成功请求，并在 `/metrics` 中核对产品与指标。指定 `BCM_LIVE_FROM` 和 `BCM_LIVE_TO`（RFC3339）可改为验收历史补采，检查每个落库点的原始时间戳都位于所选区间，并可追溯到成功的时序请求。两种验收遇到空结果都会失败。临时库独立于运行中的采集器，测试结束后自动清理。

全仓本地验收可用 `mise run test-full-local` 同时启用真实数据库与 Prometheus。真实账号全目录验收另外提供逐产品报告和资源清单断言。[全量测试记录与复测命令](docs/testing/full-test.md)

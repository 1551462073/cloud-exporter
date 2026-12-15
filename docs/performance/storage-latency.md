# cloud-exporter 磁盘性能与延迟评估

磁盘及读取实测于 2026-11-24，SQLite v2 写入复测于 2026-11-25。环境为 macOS 本地部署，输入为百度云 BCM 合成数据。

在 **Apple 内置 SSD AP0512Z（500.28 GB）和 APFS** 上，单次 4 KiB 随机读的 P95 为 **60 µs**。采集器在热缓存下按序列 ID 查一个最新点平均 **7.6 µs**，归档并处理一页 100 个样本平均 **1.11 ms**。客户端通过本机 HTTP 抓取 1,000 条序列的 P95 为 **6.39 ms**。

## 实测环境

| 项目 | 本次条件 |
| --- | --- |
| 主机 | Apple M4，10 核，16 GiB 内存，macOS 26.6.1 arm64 |
| 磁盘与卷 | Apple SSD Controller，APPLE SSD AP0512Z，500,277,792,768 字节，设备逻辑块 4,096 字节。APFS 数据卷 `disk3s1` → 物理分区 `disk0s2` → 内置设备 `disk0` |
| 数据位置 | 仓库、fio 临时文件、Go 测试库均位于 `/System/Volumes/Data`。测试前该卷可用空间约 162 GiB |
| 应用栈 | Go 1.26.11，modernc.org/sqlite v1.62.0，运行时 SQLite 3.54.1，数据库和 WAL 同盘 |
| 实际连接设置 | WAL，`synchronous=FULL (2)`，页大小 4,096 字节，自动检查点 1,000 页，`fullfsync=0`、`checkpoint_fullfsync=0`。应用连接池上限为 1 |
| 负载 | fio 与应用先后运行。应用基准使用 `-cpu=1`，单客户端串行，读取测试前已写入数据并预热快照。云 API、跨机网络和远端写入确认不计入本地耗时 |

设备型号由 `system_profiler SPNVMeDataType` 核验，卷和物理存储映射由 `df`、`diskutil info` 核验。SQLite 参数从采集器打开的测试连接查询。macOS 的 `fullfsync` 是独立开关。本文的“提交”指操作返回成功，断电持久性未做故障注入验证。[SQLite 同步设置](https://sqlite.org/pragma.html#pragma_synchronous) · [SQLite fullfsync](https://sqlite.org/pragma.html#pragma_fullfsync)

## 文件 I/O

fio 3.42 使用 256 MiB 普通测试文件，单作业、队列深度 1，任一时刻仅有一笔 I/O 在途。下表为三轮测试各指标的中位数。吞吐单位为 MiB/s（1 MiB = 1,048,576 字节），P50、P95、P99 来自单次 I/O 的总延迟分布。四项使用 `direct=1`，fio 在 macOS 上通过 `F_NOCACHE` 请求绕过文件数据缓存，设备内部缓存仍可能参与。[fio 的 macOS 实现](https://github.com/axboe/fio/blob/fio-3.42/os/os-mac.h)

| 操作 | 每轮 I/O 数 | 吞吐 MiB/s | IOPS | P50 | P95 | P99 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 MiB 顺序读 | 256 | 1,652 | 1,652 | 578 µs | 840 µs | 995 µs |
| 1 MiB 顺序写 | 256 | 4,000 | 4,000 | 247 µs | 297 µs | 342 µs |
| 4 KiB 随机读 | 8,192 | 69.9 | 17,886 | 55 µs | 60 µs | 66 µs |
| 4 KiB 随机写 | 8,192 | 38.7 | 9,906 | 75 µs | 334 µs | 399 µs |

顺序读三轮为 **1,590–2,415 MiB/s**，顺序写为 **3,606–4,339 MiB/s**。这是短时间、预先填满的文件上的结果。顺序写每次等待写调用完成，未逐块执行同步。较长时间持续写入、盘接近写满以及业务竞争时的吞吐需要单独测试。

**每写 4 KiB 就同步一次。** 另用缓冲随机写加 `fsync=1`，每轮写 4,096 次，fio 记录 4,095 次同步。该负载整体约 **250 次写/秒（0.98 MiB/s）**。仅同步调用的 P50 为 **3.82 ms**、P95 为 **4.08 ms**、P99 为 **5.01 ms**。这些分位数取自 fio 的 `sync.lat_ns`。整组吞吐涵盖写入和同步。SQLite 有自己的 WAL 写入、批处理和同步策略，两组结果不能按样本数量直接相乘。

## 采集器在同一块盘上的表现

读取测试分别准备 100 或 1,000 条 BCM 序列，每条序列 100 个点。下表的平均耗时取五轮各自均值的中位数，P95 和 P99 分别取五轮对应分位数的中位数。一次 HTTP 抓取会写审计，返回每条序列的最新值及原始采样时间。客户端计时到读完整个响应。

| 读取操作 | 100 条序列，1 万点 | 1,000 条序列，10 万点 |
| --- | ---: | ---: |
| 按序列 ID 查最新点 | 7.7 µs | 7.6 µs |
| 同一序列读 100 个时间戳与数值 | 32.0 µs | 34.8 µs |
| 按请求 ID 读出并解压一页 100 点 JSON | 16.0 µs | 16.2 µs |
| 按抓取 ID 追溯当次全部样本与来源 | 72.2 µs | 2.56 ms |
| 完整抓取 `/metrics` | 459 µs | 4.34 ms |
| 完整抓取 P95 | 782 µs | 6.39 ms |
| 完整抓取 P99 | 930 µs | 11.44 ms |

写入测试使用一条序列、每页 100 个新时间戳、一个 Remote Write 目的端。完整本地处理包含请求归档、响应压缩落库、读取归档、标准化、更新最新值和发送队列事务提交。输入为已经脱敏的请求和响应。下表使用 v2 库，记录各路径五轮测试的均值、P95、P99 各自的中位数。每页都是新时间戳，重复时间戳的校验和历史修订应按其实际占比另测。

| 写入路径，每次 100 点 | 平均耗时 | P95 | P99 |
| --- | ---: | ---: | ---: |
| 从已归档响应开始，直到样本与发送队列提交 | 0.97 ms | 1.31 ms | 2.26 ms |
| 从请求归档开始，直到样本与发送队列提交 | 1.11 ms | 1.56 ms | 2.39 ms |

同批处理 100 点会分摊索引定位与事务成本。以 10 万点测试库为例，批量读回同一序列的 100 点，平均每点约 **348 ns**。单独发起一次最新值查询仍需 **7.6 µs**。容量规划应以实际每批点数、同时抓取方数量和整次请求尾延迟为依据。

## 如何评估部署盘

| 部署介质或现象 | 应优先对照的数值 |
| --- | --- |
| 本地 NVMe 或 SATA SSD | 用相同块大小和队列深度比较 4 KiB 随机 I/O、同步 P95，再看完整 100 点批次的 P95。顺序带宽主要反映连续搬运大块数据的能力 |
| 云块存储 | 在 exporter 实际挂载的数据盘、相同文件系统和实例上复测，记录卷容量、配置的 IOPS/带宽和突发额度。用持续负载覆盖预期采集高峰，同时抓取 `/metrics`，观察写入与抓取的 P99 |
| 机械盘或共享盘 | 单独测缓存预热、工作集超过内存和读写并发三种负载。随机读、同步写与其他进程的排队会影响耗时，优先看整批提交和抓取尾延迟 |

本次有实测数据的介质为上述 Apple 内置 SSD。其他介质的数值需在目标盘取得。验收时可将抓取 P99 与部署配置的 `scrape_timeout` 比较，并检查一个完整调度周期能否完成采集、转换并消化发送队列。本次微基准未覆盖冷启动、长时间混合负载和公网云 API 耗时。

## 在目标盘复测

在仓库根目录运行以下脚本，将 `volume_dir` 设为实际数据卷上的可写目录。脚本新建独立目录，将临时数据库和测试文件一起放到该卷。fio 和 Go 基准按顺序执行。fio 传入精确字节数，便于核对块大小。

```sh
set -eu
volume_dir=/path/to/data-volume
bench_dir=$(mktemp -d "$volume_dir/cloud-exporter-bench.XXXXXXXX")
mkdir "$bench_dir/go-data"
df -h "$bench_dir"
fio --version
mise exec -- go version

disk_case() {
  name=$1
  shift
  fio --name="$name" --filename="$bench_dir/probe.bin" --ioengine=psync \
    --numjobs=1 --iodepth=1 --size=268435456 --invalidate=0 \
    --randseed=20261124 --lat_percentiles=1 --percentile_list=50:95:99 \
    --output-format=json --output="$bench_dir/$name-$round.json" "$@"
}
round=0
disk_case fill --rw=write --bs=1048576 --direct=1 --end_fsync=1
for round in 1 2 3; do
  disk_case seqread   --rw=read      --bs=1048576 --direct=1
  disk_case seqwrite  --rw=write     --bs=1048576 --direct=1
  disk_case randread  --rw=randread  --bs=4096 --direct=1 --io_size=33554432
  disk_case randwrite --rw=randwrite --bs=4096 --direct=1 --io_size=33554432
  disk_case syncwrite --rw=randwrite --bs=4096 --direct=0 --io_size=16777216 --fsync=1
done

TMPDIR="$bench_dir/go-data" mise exec -- go test ./tests/integration \
  -run '^$' -bench '^(BenchmarkRead|BenchmarkPipeline)$' \
  -benchmem -benchtime=1s -count=5 -cpu=1 > "$bench_dir/application.txt"
```

核对每个 fio JSON 的 `jobs[0].error` 为 0。顺序和随机 I/O 读写看 `read` 或 `write` 下的 `bw_bytes`、`iops` 和 `lat_ns.percentile`，同步等待单看 `sync.lat_ns.percentile`。Go 的 `ns/op` 是轮内均值，`us/p95` 和 `us/p99` 是请求或批次分位数。运行结束后可删除新建目录里的 `probe.bin`，保留 JSON 和 Go 输出用于横向比较。[读取基准](../../tests/integration/read_bench_test.go) · [写入基准](../../tests/integration/pipeline_bench_test.go)

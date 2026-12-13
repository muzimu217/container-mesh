# M5-26 设计稿 · 多连接聚合（SSH③，网主点名第一刀）

> 状态：设计稿（2026-12-13，实现线产出、主代理验收通过）。实现未开工。
> 依据：真 WAN 单流 0.14 MiB/s（3% 丢包把 CUBIC 单窗压进自持塌陷；quic-go v0.55 CUBIC 无公开旋钮）；消融已证 N 独立连接 ≈N×（N=8 ×7.34，`internal/mesh/bench_multi.go/.test` shaped-wire 数据）；同连接多流 = 0×（产品 listener 串行 serve 流会死锁）。

## 1. 触发

只聚合 **send-to 文件面**（msg/exec/ping/中继不聚合）。默认期 3 起自动：传输中采样既有 per-conn 仪表（`Link.Loss` 的 CwndMean、InFlight/Cwnd），`cwnd_mean < 64KiB` 且 `inFlight/cwnd ≥ 0.8` 连续 2 样本即现场扩池，拨号按 Stagger 200ms 错峰。旋钮 `--aggregation auto|off|N`（默认 auto）；<16MiB 不聚合；N 默认 4、上限沿 bench 的 64。

## 2. 数据面

逐块动态分摊（工作窃取）：按 aggChunkSize（=fileChunkSize）切块，发送侧 aggPool 持原子块游标，N 连接各一条会话当 worker 领块（窗口异质自平衡）。块头含 transferID/chunkIndex/offset/len（帧只加法）。接收侧 aggAssembler 独占 .part fd（pwrite 按 offset），账本 = 块位图 + 原子已收计数；位图满 → 整文件单遍 sha256 对 FileHeader.SHA256（乱序不可增量算，终验在组装后）→ `publishMeshNoClobber` → "done <sha>"。消息束不聚合（单帧 ≤64KiB）。

## 3. listener 侧

连接级已并发（acceptLoop → go handle），死锁只在 handle 的串行 AcceptStream → serveStream 循环；聚合取 **N 连接 × 每连 1 流**绕开它。期 2 顺带 serveStream 每流 goroutine 并发，保留成功路径 `st.Close`（流回收守卫）。接收侧按 transferID 隔离并发同名传输，终验后仍走 no-clobber。新 Kind（file-agg）在 serveSession 派发表加一行，旧对端回 unknown hello kind 即回落信号。`--no-exec` 不相交（只门 KindExec）；InboxDir 未配仍拒；MaxFileBytes 由 assembler 按总长查一次。

## 4. 回落

逐连接试错，不做显式协商：连接 1 发 agg hello，被拒/未知 → 整传输退回现有单流 SendFile（字节不动）；接受后开 2..N，任一被拒即除池；池归零才中断留 .part（续传归 M5-7）。hello ack 即协商，零往返。

## 5. 守卫（先红后绿）

| # | 行为 | 变异点 |
|---|---|---|
| G1 | wireSim 3% 丢包须扩池=2，回环须池=1 | 改阈值即红 |
| G2 | N=2 注入时延不对称致乱序到齐，组装 sha = 源 | 改 offset 即红 |
| G3 | stub 拒 agg hello → 单流完成、无 .part 残留 | 去回落即红 |
| G4 | 两连接各写块数>0（改串行即红） | 串行 serve 即红 |
| G5 | shaped-wire N=2 ≥2× 单流 | 改触发阈值即红 |
| G6 | **真 WAN send-to N=2 聚合 ≥3× 同日同窗单流基线，附 RTT p50/丢包/两端/日期条件，记 DEV-KPI.md，回环不作数**（M5-15 口径，基线 = 消融 ×7.34） | — |

回归：hello 派发 session 测试 + e2e 全套绿。

## 6. 风险与撞车

M5-7：块头属其「帧只加法」，账本须在其后落；排程 T0+3 串行衔接，不并行改 direct。M5-27：get 拉取复用同帧反方向，收发对称使其白得聚合。M5-16（独占 T0+5~6）：聚合全在 deviceTLS 之上、复用同一 DialDirect pin，其窗口内不碰 listener TLS。中继零接触。风险：N 窗口挤同瓶颈单流（默认限 4）；NAT 限多 UDP 端点（Stagger 缓解）；乱序 pwrite 伤顺序 IO。

## 7. 分期

- **期 1** 最小闭环（N=2、仅显式旗标）：新 `internal/mesh/aggregate.go`（aggPool/aggAssembler/aggConfig/Kind/DialConfig.Aggregation），send-to 加 `--aggregation`（默认 1=关）。验收：G2/G3/G4 绿 + N=2 端到端 sha 相等 + 本地 -race 全绿。
- **期 2** N 连接：池扩 N、Stagger、per-conn loss 汇总（沿 benchMultiResult 的 1:1 求和规则）、失连重领块。验收：G1/G5 绿，N=4 ≥3×。
- **期 3** 自适应：塌陷信号自动扩池 + 默认 auto + 16MiB 门槛。验收：G6 真 WAN 数字带测量条件进 DEV-KPI（×7.34 基线复测），CLI 默认行为文档化。

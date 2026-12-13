# M5-27 设计稿 · `cmesh get` 拉取方向 + 直连与中转断点续传

> 状态：设计稿（2026-12-13，实现线产出、主代理验收通过）。实现未开工。
> 现状：send-to 单向推；直连 .part/seek 续传已在树（`internal/mesh/direct.go:172,1282-1326,1412`）；中转与直连共用 receiveFile 但无续传驱动；无拉取方向。复用既有件，新增面收敛为**一个 Kind、两条 JSON 线、一组源端校验**。

## 1. 帧协议（只加法）

新 Kind `KindFileGet = "file-get"`。直连：hello 白名单（direct.go:992）与 serveSession 分派（1030）各加一条；中转：`RelayOpen.Kind` 透传同一字符串（trunk 现不校验 Kind 值——实现时复核，若有白名单则加条目），目标端走 ServeRelayedSession 同一分派。**两条载体同帧**：业务层只见 Session；wire.FrameType 与 trunk 二进制记录族**零改动**（FrameMeshRelayData 载荷不透明、verbatim splice 不变）。

会话内沿 4B 长度前缀帧 + `err: ` 约定：
1. CLI→源：`PullRequest{Path, ResumeFrom}` 一行（≤MaxHelloBytes）；
2. 源→CLI：`PullManifest{Name, Size, SHA256, ServeFrom}` 一行（ServeFrom = 源实际起始 offset，0≤ResumeFrom≤Size 否则取 0）；拒绝回 `err: <原因>`；
3. 体：裸字节流自 ServeFrom 起（复用 sendFileBody 1MiB 分块 + 滚动 60s 写限），发完半关闭（FIN），读侧留收裁决；
4. CLI→源：`done <sha>` / `err:` 裁决线，供源端 OnGet 审计回调（与 OnFile/OnExec 对称）。offset 续传即 1/2 两线的 ResumeFrom/ServeFrom，不另设二进制帧。

## 2. 续传语义

- 布局：CLI 侧 `<out>.part` + `<out>.part.meta`（JSON{Size, SHA256}——上次 manifest 快照）；源端只读不落盘。
- 握手：CLI stat .part（常规文件且 ≤ manifest.Size 才有效，Round 106 规则）→ ResumeFrom = partSize → 收 Manifest → 比对 meta.SHA256 与 manifest.SHA256：相等则自 ServeFrom 追加；不等（源变）→ Abort、删 .part+meta、带 ResumeFrom=0 重拨一次。发端 seek、收端 append，收端字节数为准。
- 源变检测选型：**manifest 全量 sha256 比对**。不用 mtime+size（同尺寸同 mtime 改动漏检、精度跨平台不可靠）；不用 hash 前缀（发端多读 N 字节且只证前缀）。manifest 是终验必需件，复用它零额外 IO；语义是「整文件没变」，源变宁可整重来也不 publish 错文件。
- 完成：终验通过后 link-then-remove 原子 rename（复用 publishMeshNoClobber 含 FAT 回退）；中断保 .part+meta；hash 失配删 .part。
- 不覆盖：`--out` 已存在 → 拨号前即拒（`--force` 放行）；publish 仍走 noclobber 防 TOCTOU。CLI 拒 `--out` 尾 .part（自身簿记后缀）。

## 3. get 方向边界（源端，默认收紧）

- 只服务常规文件：路径 Abs+EvalSymlinks → **包含性检查**（解析结果必须落在 share-root 内，含符号链接逃逸，逃逸即拒）→ Open+IsRegular（目录/socket/设备拒）；相对路径按 share-root 根解释；v1 不支持目录。
- 权限默认收紧：share-root 默认 `<state>/share`，空/不存在 → 拒绝并给可操作提示（对齐 inbox 话术）；`--share-root PATH` 调整（设 / 即全盘，显式意图）。**get 进 mesh 不默认授予读任意文件——与 exec 默认放行不同向**：get 是纯读原语、可脚本化批量外带；此默认记 decisions。
- 大小上限沿用 MaxFileBytes 语义，源端 cap。

## 4. sha256 终验口径

源端只在应答时算一次全量 manifest（成本与现 send-to 相同；8GiB 首字节延迟是已知代价，manifest 缓存记候选池不进本任务）。收端终验 = 磁盘前缀（hashPartialFile）+ 本次到达字节拼全量，与 manifest 比对，通过才 publish。分段续传不改口径；每次续传重读前缀入 hash（O(N) 读可接受，滚动 hash 持久化记候选）。

## 5. CLI

`cmesh get <设备ID> --remote <路径> --out <本地> [--force] [--timeout] [--state/--device-passphrase/--network]`，--out 必填。输出：续传 `resuming from N/M`；完成 `got <name> (N bytes) from <id>` + sha256；中断 `transfer interrupted at N/M — re-run to resume`（退出 1）；远端拒绝 `remote refused: <线>`（not-regular / escapes share root / exceeds cap / no share root 可区分）；已存在 `already exists (use --force)`；用法错 2。

## 6. 守卫（先红后绿，每条一条行为）

G1 源端拒目录/符号链接逃逸（变异：去包含性检查→红）· G2 share-root 未配置拒绝（变异：默认放行→红）· G3 offset 握手：请求 N，体恰为 file[N:]，Manifest 字段精确（变异：丢 seek→红）· G4 源变：meta≠manifest → 不收体、删 .part、零位重试成功（变异：去比对→红）· G5 中断保 .part+meta，resume>0，终文件逐字节相等+sha256 相等（直连、中转各一遍）· G6 noclobber：--out 存在拒绝且原文件不动；--force 替换 · G7 终验含磁盘前缀（篡改前缀必须拒 publish；变异：跳 hashPartialFile→红）· G8 Kind 只加法：未知 kind 仍拒；file-get 直连/中转 hello+open 均达 receiveGet · G9 P-7：续传字节计入 chargeBytes（变异：豁免→红）· G10 非对齐尺寸表 {0,1,4095,4097,65537,1048577,…} get 全绿 · G11 失败三形态（中断/失配/已存在）CLI 文案可区分。

对齐 M5-11：G6/G7/G10/G11 即其三判据在 get 方向的镜像；M5-11 对账先行，同守卫只留一份不重开。

## 7. 风险与撞车

SSH③（M5-26）：按执行案「先 M5-7 帧协议、③紧随」，不并行改 direct 路径。不共用块账本：.part+meta 簿记归文件层，Session 之下任意传输受益；③将来若按 N 连接分片单文件，自引 chunk 账本并与 offset 模型对齐，届时记 D。M5-11：noclobber/尺寸表/失败形态守卫共用，先对账避免双份漂移。trunk 记录族**零改动是硬边界**；唯一触点 RelayOpen.Kind 新值。流额度/credit 机制不动。P-7 口径：续传重拨重复计费（判据如此要求），文档写明，不做豁免。中转大文件续传按 M5-27 判据须 175 真机核验；缺环境按规矩报用户，不以「标注待验证」代替。

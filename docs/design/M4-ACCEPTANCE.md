# M4 验收清单：外部验收与真实环境复测

> **位置**：三层文档的第三层（具体怎么验）。上层：[`../REQUIREMENTS.md`](../REQUIREMENTS.md)（要什么）、
> [`../DESIGN.md`](../DESIGN.md)（用什么结构）、[`../PLAN.md`](../PLAN.md)（做到哪一步）。
> 本文的读者是**下一个外部测试员**——你不需要读过本仓库的历史，只需要照着 §4 抄命令。
>
> **状态**：本文是**验收方法**，不是验收结果。文中所有 `[实测]` 数字都注明出处（轮次/决策号）；
> 未标 `[实测]` 的期望值一律是**判据**，不是已经发生的事实。
>
> **本文回答什么**：M4 的每个能力，**谁能验**、**怎么验**、**期望什么**、**卡住了该找谁**。
>
> **版本**：V1（2026-11-19）。对应 `develop@96fdef8`。

---

## 0. 一句话摘要

M4 的外部四线（oh-no / doubao / kuku / netns）反复卡住的**不是产品行为错**，而是**结构性够不到**：
某些验收项**必须在锚点本机跑**（名册文件在锚点上），某些需要**值守先签发凭证**，
某些被**测试拓扑伪影**（hairpin、私网地址被出口策略拦）挡住。

因此本文的三条组织原则：

1. **能力矩阵**按「谁能做」分列，不按功能分组——外部代理拿不到的东西，不要写进它的任务单。
2. **「结构性够不到」清单**（§3）单独成章，写成给下一个测试员的说明书。
3. **每条命令都带退出码和期望输出片段**（§5），让人能直接照抄，不靠猜。

---

## 1. 角色与术语

| 术语 | 指谁 | 能碰什么 |
|---|---|---|
| **锚点 / anchor** | 跑 `cmesh serve-discovery` 的那台机器 | 名册 `members.json`、账号公钥、凭证签发、面板令牌、trunk 开关 |
| **成员设备** | 跑 `cmesh join` 的机器 | 自己的 `device.json` / `discovery.json` / `inbox/`；**没有名册** |
| **值守** | 协调者（主代理；六道门见 `../CONVENTIONS.md` §6） | 签发凭证、放行 push、给外部代理派单 |
| **外部代理** | oh-no / doubao / kuku / netns / muse 四线测试员 | 在自己的环境里跑命令、回报证据 |
| **网主** | 用户 | 授权测试主机、授权 reboot、批准发布动作 |

**测试主机铁律**（`docs/decisions.md` D78 第 1 条）：**测试主机必须由网主指定**。
`175.24.139.148`（blackevil.cn）是当前唯一授权的容器网格测试主机。
不要从 `~/.ssh/config` 的别名里随便挑一台——把别的项目的生产机当测试机用，已经发生过一次，
代价是几小时和一轮错误结论。

---

## 2. 验收矩阵

**列的含义**

- **验证方式**：怎么判定通过。
- **需要的权限/角色**：这件事物理上谁才能做。
- **谁能做**：外部代理 / 值守 / 需网主授权。

**行的含义**：一个可独立判定的验收项。**一个格子 PASS 不代表整行 PASS**——每格单独记。

### 2.1 组网与身份

| # | 能力 | 验证方式 | 需要的权限/角色 | 谁能做 |
|---|---|---|---|---|
| A1 | `init` 建设备身份 | `cmesh init --state DIR` 后 `device.json` 存在、退出码 0 | 本机写权限 | 外部代理 |
| A2 | `account create` 建账号 | 同上，产出 `account.json` | 本机写权限 | 外部代理（**但账号持有方是网主侧角色**） |
| A3 | `account show` 取账号公钥 | stdout 出现 `pubkey.b64 ` / `pubkey.hex ` 两行 | 账号口令 | 值守 / 网主 |
| A4 | `account device-add` 把本机签进账号 | 产出 `<deviceID>.cert.json`，退出码 0 | 账号 + 设备口令 | 外部代理（锚点自己） |
| A5 | `invite` 生成入网串 | `cmesh invite --disc host:port` 打印 `cmesh://join?…` | 无 | 外部代理 |
| A6 | **邀请式 join**（人工审批路径） | `join <invite>` → 打印 `PUBKEY` → 所有者 `account authorize --pub` → 证书落 `certs/` → joiner 打印 `approved: this device is now a member` | 账号所有者（批准那一步） | 外部代理 + 值守配合 |
| A7 | **凭证式 join**（一条命令入网） | `cmesh join --cred <串>` 退出码 0，stderr 含 `Enrolled with a team credential` | **一份锚点签发的凭证** | **外部代理（但凭证必须先由值守签发）** |
| A8 | 凭证额度生效 | 用 `--max-devices 2` 的凭证，第 3 台入网被拒，文案含 `credential quota exhausted` | 凭证签发权 | 值守 + 外部代理 |
| A9 | ✔ | 5931111f483ae0fdef9d125e39f3a1f7fcd03ecf | internal/cli/cred_expiry_e2e_test.go:TestExpiredCredentialIsRefusedEndToEnd; mutation:internal/cli/cred_expiry_e2e_test.go:308（★ 记录就是这条守卫自己的变异记录：★ 把 internal/identity/delegation.go:125 的 `if now.After(d.ExpiresAt)` 中性化 ⇒ 锚点对已过期凭证回了 HTTP 200 / ok:true，设备进了网络，这条红；★ ★ 而把 internal/cli/join_cred.go:127 单独中性化 ⇒ 这条仍绿（客户端在 discovery.go:847 的 cred.Verify 就拒了），★ ★ 两处一起中性化才红、★ ★ 且红在 phase 1） | 值守（本地） | 2026-11-30 |
| A10 | 成员自续期 | 长跑 `join --cred`，观察 stderr 的 `certificate renewed` | 短 TTL 凭证 | 值守（用 `certRenewIntervalHook` 压缩） |
| A11 | 成员退出（LEAVE） | 对 join 进程发 SIGTERM，锚点视图 ≤3s 变 offline（预算 P-5b） | 本机进程控制 | 外部代理 |

### 2.2 状态与连通性

| # | 能力 | 验证方式 | 需要的权限/角色 | 谁能做 |
|---|---|---|---|---|
| B1 | `status`（成员视图） | `cmesh status` 退出码 0，列出成员、online、endpoints、last_seen | 成员设备 | 外部代理 |
| B2 | `status --probe <id>` | `reachability=direct` 或 `relay`；**无 probe 时必须是 `unknown`，不得伪造** | 成员设备 | 外部代理 |
| B3 | `mesh ping`（直连 RTT） | `--- <id>: N/N pings, lost 0 (0.0%), p50 …, link=direct` | 成员设备 | 外部代理 |
| B4 | `mesh ping`（中转） | 输出含 **`link=relay via=<锚点deviceID>`** | 成员设备 + 干道已接通 | 外部代理 |
| B5 | `msg`（按名消息） | 发送端 stderr `delivered 1 message(s) to <id>`；接收端 join 进程打印 `📩 from …` | 成员设备（两端都起 join） | 外部代理 |
| B6 | `send-to`（按名文件） | 发送端 `receiver verified` + sha256；接收端 `📬 from …` 且本地 sha256 逐字节相等 | 成员设备 | 外部代理 |
| B7 | `run`（内置只读动词） | `cmesh run <id> @info` 输出 `hostname/os/version/go` 五行 | 成员设备 | 外部代理 |
| B8 | `run @cat` 大输出 | 4095 / 4096 / 4097 / 65536 / 1048576 B 全部字节精确 | 成员设备 | 外部代理 |
| B9 | `bench` 双向吞吐 | 输出 `direction=both size_each=… sent=… received=…` 且 sent==received | 成员设备 | 外部代理 |
| B10 | `bench` 字节完整性 | 4096/1MiB/8MiB/32MiB 与**非对齐尺寸**（4095/4097/65537/1048577/33554431）双向 sent==received | 成员设备 | 外部代理 |

### 2.3 撤销、拆流、配额

| # | 能力 | 验证方式 | 需要的权限/角色 | 谁能做 |
|---|---|---|---|---|
| C1 | **撤销拆流（直连）** | 撤销后既有会话在一个推送往返内被销毁 | **锚点**（名册在锚点） | 值守（锚点侧） |
| C2 | **撤销拆流（中转）** | 中转活流被强制拆掉（abort，非 FIN） | 锚点 + 干道 | 值守 |
| C3 | 撤销后新握手被拒 | **三条路各有一种「不是成员」的表现，每一种都要能被认出来**：① **新握手**（直连拨号）**失败**（不要求错误文本）；② **常驻 join 进程**在自己被移出名册时，stderr 报 `membership lost`，并点名 `member list`（告诉操作员去哪儿查）；③ **一次性命令**（`mesh ping` / `msg` / `send-to` / `run` / `bench`）拿不到成员视图时报 `removed from this network`，**不得**报成「发现节点不可达 / 尚未批准」 | 成员设备 | 外部代理 |
| C4 | `cred revoke`（凭证吊销，级联踢出） | 输出 `N device(s) left the network` 并列出 ID；名册里该凭证的成员消失 | **锚点**（`members.json` 在锚点） | 值守 |
| C5 | `cred list`（含吊销列表） | 末尾出现 `revoked credentials in …` 一节 | **锚点** | 值守 |
| C6 | 凭证预吊销（未入网也能吊销） | 全新锚点（无 `members.json`）上 `cred revoke --cred-id X` 退出码 0 | **锚点** | 值守 |
| C7 | 吊销防复活 | 被吊销的凭证再次入网被拒，文案 `credential X has been revoked` | 锚点 + 外部代理 | 值守 + 外部代理 |
| C8 | 中转配额（流数 / 速率） | `--relay-max-streams` / `--relay-max-bytes-per-sec` 生效；超限报 `quota exceeded` | 锚点（开关在锚点） | 值守 |

### 2.4 面板

| # | 能力 | 验证方式 | 需要的权限/角色 | 谁能做 |
|---|---|---|---|---|
| D1 | 面板页面可达 | `GET /panel` → **308** → `GET /panel/` → 200；308 带 `Cache-Control: no-store` | 锚点 + 面板令牌 | 外部代理（令牌由值守给） |
| D2 | 面板令牌三态 | 无令牌 → 401；`?token=` 查询串 → **401**（只认 header）；`X-Panel-Token: <tok>` → 200 | 同上 | 外部代理 |
| D3 | 面板无假数据 | 页面/产物里 `strings`/`grep` 命中 0 个演示设备名与假遥测字段 | 锚点二进制 | 外部代理 |
| D4 | 面板名册真实性 | 3D 场景设备数 == `GET /api/mesh` 的 `members` 长度。**名册节点的状态由 payload 字段判定**（`online` / `is_anchor` / `endpoints.length` / `transport`），**且图例与节点列表一一对应** —— 图例字形集合 == 名册可达状态集合（不多不少），每条图例文案所述状态 == 该字形在渲染分支中的判定条件（文不对物即红）。**渲染层**：真实浏览器、≥2 成员形态，① 面板公布的设备数与 `members` 长度相等；② 节点列表里出现的**每个字形**都能在图例里找到对应行，**且图例里每一行都在节点列表里出现过**（不多不少）；③ 按字形统计的节点数之和 == `members` 长度。Go 侧另有场景来源/发布计数/载荷一致性三面守卫与五种造假变异 | 同上 | 外部代理 |
| D5 | 离线成员保留 | 成员下线后仍出现在名册里，带 `last_seen` | 同上 | 外部代理 |
| D6 | 聚合不把缺失当零 | 某成员遥测缺失时，聚合卡显示 `未采集`，**不是** `0.0 MB/s`；**且速率单位只出现在「有值」的那一支里**（★ 单位与数字一并不出现）。**渲染层**：真实浏览器、空名册与「成员在线但无人上报速率」两种形态下聚合卡都显示 `未采集`；**Go 侧**：payload 守卫（三种名册形态下 9 个字段全为「未采集」）+ **bundle 行为守卫**（★ 把已提交 bundle 里那张卡的判定表达式在「无人上报」情景下求值，★ 结果必须是 `未采集` 且速率单位必须不出现；★ 有人上报 12.5 时必须打印 `12.5` 与单位）+ 五条变异（★ 含「把渲染点的守卫去掉 ⇒ 卡片打印 `0.0 MB/s`」这条）| 同上 | 外部代理 |

### 2.5 中转（干道）四项

前置：D76 裁定**默认同端口双 ALPN**（`--relay-port 0`），网主不必再开端口。

| # | 能力 | 验证方式 | 需要的权限/角色 | 谁能做 |
|---|---|---|---|---|
| E1 | 锚点开干道 | `serve-discovery --relay-trunk` 启动横幅出现 `relay trunk: ON`；**不加**该开关时必须是 `relay trunk: off` | 锚点 | 值守 |
| E2 | 纯出站成员加入干道 | `join --relay-trunk <锚点可达地址> --relay-trunk-id <锚点deviceID>` | 锚点地址 + 锚点 deviceID | 外部代理（参数由值守给） |
| E3 | 中转四项 | `mesh ping` / `msg` / `run @info` / `send-to` **全部走中转**且成功 | 同上 | 外部代理 |
| E4 | 中转端到端加密 | **① 端到端层**：干道看得见的那条管道上业务明文出现 **0 次**（干道两腿都查）；**且同一套抓包装置在**「清空 TLS 的明文载体」上跑真实封印时，明文仍出现 **0 次**（此时封印是载荷与线之间唯一的东西）；**② 传输层**：授权主机上 tcpdump 抓包，明文出现 **0 次**（**这一格归 TLS，与 E4 的 E2E 主张分开记账** —— 出厂路径的 E2E 封印在 TLS 之上，网卡上永远是 TLS 密文，**判据不要求「关掉 E2E 就能在线上抓到明文」**，那个状态在架构上不存在）；**③ 正向对照**：**同一套抓包装置**，在明文确实在线上时必须能抓到它（清空载体上的真封印 ⇒ 标记必须命中） | 网卡抓包权限 | **需网主授权**（在授权主机上抓包） |
| E5 | 中转大文件 | 3 MiB 经中转 `receiver verified`，双端 sha256 逐字节相等 | 同 E2 | 外部代理 |
| E6 | 撤销对中转活流生效 | 撤销后中转流被拆；请求方看到可操作的拒绝理由 | 锚点 | 值守 |
| E7 | 直连优先未回归 | 中转可用时，`mesh ping` 到**有端点的**成员仍报 `link=direct` | 成员设备 | 外部代理 |

### 2.6 安装、发布、systemd

| # | 能力 | 验证方式 | 需要的权限/角色 | 谁能做 |
|---|---|---|---|---|
| F1 | 安装器下载 + 校验 | `cmesh-install` / `install.sh` 下载 + sha256 校验 + 落盘，退出码 0 | 目标机 root | 外部代理（需 root） |
| F2 | `cmesh verify` 本地校验 | 匹配 → rc=0；篡改 → **rc=1** 且拒绝执行 | 无 | 外部代理 |
| F3 | 版本目录权限 | 安装后 `versions/<v>/` 是 **0755**（不是 0700），非特权用户能执行 | 目标机 | 外部代理 |
| F4 | systemd 启动 | `systemctl enable --now` → active；`journalctl` 有日志 | 目标机 root | 外部代理（需 root） |
| F5 | systemd 优雅停止 | `kill -TERM` → **`ExecMainStatus=0`**（不是 143）；端口立即可重绑 | 同上 | 外部代理 |
| F6 | systemd 崩溃自愈 | `kill -9` → **systemd 自己把进程带回来**（新的 MainPID + `NRestarts` 递增 + unit 回到 active）；恢复时间**以实测上报**（出货 unit `RestartSec=5s` ⇒ 实测 **5.04–5.16 s**，恢复时间 = `RestartSec` + 调度）；判据**不要求**「≤5 s」那个硬预算（出厂 unit 满足不了字面的 ≤5s） | 同上 | 外部代理 |
| F7 | 卸载语义 | `--uninstall` 保留状态；`--purge` 删状态 | 同上 | 外部代理 |
| F8 | **reboot 恢复** | 重启后服务自动起来、成员仍在网 | **需要重启生产服务器** | **需网主授权** |
| F9 | ✔ | 5931111f483ae0fdef9d125e39f3a1f7fcd03ecf | tools/mkrelease/manifest_test.go:TestTheManifestDigestsMatchEveryArtefact; tools/mkrelease/manifest_test.go:TestTheManifestNamesExactlyTheArtefacts; tools/mkrelease/main_test.go:TestAssembleProducesCompleteRelease; mutation:tools/mkrelease/mutation_test.go:76（★ 变异：★ 把 writeSums 的摘要换成常量 ⇒ 只有 TestTheManifestDigestsMatchEveryArtefact 红，★ 而旧守卫保持 GREEN）; mutation:tools/mkrelease/mutation_test.go:96（★ 变异：★ 让清单写出不存在的名字 ⇒ 只有 TestTheManifestNamesExactlyTheArtefacts 红，★ 而旧守卫保持 GREEN）; docs/ROUND-LOG.md:6489（★ ③ 外部实测：★ gh release view v1.0.0-rc2 资产 20 个、★ SHA256SUMS 19 行、★ 逐行摘要 19/19 相符、★ 20 个资产 URL 全部 200） | CI + 外部代理 | 2026-11-30 |
| F10 | 真实 WAN 链路 | 公网 `mesh ping` 100/100、0 丢 | **需网主指定主机 + 开放入站 UDP** | 需网主授权 |

---

## 3. 「结构性够不到」清单（给下一个测试员的说明书）

> 这一节是本文的核心。前面几轮外部复测，大部分时间**不是花在测产品上，而是花在撞一堵结构性的墙**。
> 把这堵墙写清楚，下一轮就能省掉那几轮。

### 3.1 墙一：`cred list` / `cred revoke` 读的是锚点本机的名册文件

**事实**（代码核实）：

- `cred list` 解析名册路径 `identity.IdentityPath(dir, identity.MembersFileName)`
  （`internal/cli/cred.go:145-151`），即 `<state>/members.json`。
- 名册**只有锚点有**。成员设备的 state 目录里只有 `device.json` + `discovery.json`。
- 程序**能分辨这两种目录**（`internal/cli/cred.go:124-143`）：目录里有 `discovery.json`
  或 `device.json` → 判定为「成员设备」；否则判定为「锚点」。
- 因此在**成员设备**上跑 `cred list` / `cred revoke`，程序明确拒绝并给出指路：

  ```
  cmesh: <dir> has no roster: the member list belongs to the discovery node, and this directory is a member's own state
  (device.json + discovery.json). Run the command on the anchor, where members.json lives.
  ```
  退出码 **1**。（[实测]：用本地构建的二进制在伪造的成员目录上跑出来的原文。）

- 在**全新锚点**（`members.json` 还不存在）上跑，程序**不报错**，而是当成空名册：
  `cred list` → `no roster yet in <dir> (this anchor has never had a member; nothing to list)`，退出码 **0**；
  `cred revoke` 则**新建**名册并写入吊销记录（这是 Round 69 修的功能缺口，见 §7）。

**结论**：**`cred list` / `cred revoke` 只能在锚点上跑。** 成员设备上跑必然 rc=1，
这不是缺陷，是设计。

**值守该怎么配合**（三选一，按成本从低到高）：

| 方式 | 值守做什么 | 测试员做什么 | 适用 |
|---|---|---|---|
| **① 值守代跑并贴输出** | 在锚点上跑 `cred list --state <锚点state>`、`cred revoke --state <锚点state> --cred-id X`，把 **stderr 全文 + 退出码**贴进回报 | 只需验证「成员是否真的被踢出」（用 `status` / 面板看） | 绝大多数情况（推荐） |
| **② 值守提供锚点的只读视图** | 把锚点的 `members.json` 摘要（成员数、各凭证 members 计数、吊销列表）作为**只读回执**发出来 | 对比自己的观察 | 测试员要断言「名册里发生了什么」时 |
| **③ 给测试员锚点侧的只读 shell** | 在授权主机上提供一个只能读 `<state>/members.json` 的入口 | 自己跑 `cred list` | 需要反复轮询名册时 |

**不要**做的事：不要因为成员设备上 `cred list` rc=1 就报缺陷——那是**结构性够不到**，不是产品错。
也不要在成员设备上「造一个 `members.json` 去试试」——那会让本地空名册覆盖锚点的真实名册。

### 3.2 墙二：没有锚点签发的凭证，就入不了网

**事实**：

- `join --cred` 的流程（`internal/cli/join_cred.go`）：解码凭证 → 用凭证里的**委派私钥**在本机签自己的证书
  → `POST <锚点>/mesh/enroll` 准入 → 然后才 announce。
- 凭证由**账号持有方**在锚点侧签发（`cmesh cred create --disc <锚点>`，
  `internal/cli/cred.go:44-103`），**凭证是秘密**（一份字符串 = 入网权限）。
- 锚点侧要挂载 `/mesh/enroll` 端点，**必须带 `--account-pub`**（`internal/cli/enroll.go:51`：
  没有账号公钥时端点直接回答 `this node cannot verify credentials: start it with --account-pub`）。

**已发生的事**：doubao 连续**五轮**卡在同一道门上——「缺锚点签发的凭证」。
第六轮由值守直接签发凭证才解开（`docs/ROUND-LOG.md` Round 69）。

**值守该怎么配合**：

- **签发凭证**：`cmesh cred create --state <锚点state> --account-passphrase <口令> --disc <锚点可达地址> --ttl 24h --max-devices 10`
  - 凭证串打在 **stdout**（叙述打在 stderr）——取值要 `2>/dev/null` **不要**丢掉 stdout。
  - 同一条输出里还有 `credential id: <ID>`（stderr），**这个 ID 是吊销的钥匙**，要一起给测试员。
- **给出锚点的 `--account-pub`**（base64 或 hex 都收，`cmesh account show` 的 `pubkey.b64` 行）。
- **给出锚点的可达地址**（写进凭证的 `--disc`，测试员不需要自己知道）。

**测试员自己能不能造凭证？** 不能。`cred create` 需要账号私钥（`account.json`），
那是**网主/账号持有方**的东西。测试员拿到的是**别人签好的凭证**，不是签发权。

### 3.3 墙三：`show-pub` 是设备公钥，`account show` 才是账号公钥

**事实**（Round 38 记录的操作坑，oh-no 实踩）：

- `cmesh show-pub` 打印**设备**公钥。
- `cmesh cred create` 的凭证要能被**账号**验签 → 要的是**账号**公钥。
- `cmesh account show` 的 `pubkey.b64` / `pubkey.hex` 两行打在 **stdout**（`internal/cli/mesh.go:370-371`）。

**取值写法**（照抄）：

```bash
ACC=$(cmesh account show --state "$ANCHOR_STATE" --account-passphrase "$PASS" 2>/dev/null \
      | sed -n 's/^pubkey.b64 //p')
```

> ⚠️ `--account-passphrase` 与 `--passphrase` 两种拼法都收（`internal/cli/mesh.go:339-340`），
> 但**其它命令不收别名**：`cred create` 只收 `--account-passphrase`，
> `join` / `status` / `msg` 只收 `--device-passphrase`，`init` 只收 `--passphrase`。
> 写错拼法会得到 `flag provided but not defined`。

### 3.4 墙四：锚点自己没有 `discovery.json`，所以锚点不能主动发起成员操作

**事实**：oh-no 在 B-4 候选里发现——锚点 `serve-discovery` 的 state 里**没有** `discovery.json`，
所以锚点自己跑 `mesh ping` / `msg` 时报 `config not found`（`internal/cli/meshcmd.go:67-71`
读的就是 `<state>/discovery.json`）。

成员 → 锚点、成员 ↔ 成员都正常。

**结论**：**锚点是「被连方」，不是「发起方」**。验收矩阵里凡是「锚点主动 ping 某成员」的项，
在当前形态下**做不了**，不要报缺陷，也不要试图在锚点 state 里手造 `discovery.json`。

**值守该怎么配合**：要验「锚点 → 成员」方向，用**第三台成员**发起（这在拓扑上是等价的，
且 netns 线的 D75 判据正是这么定的：**私网端点公告 + 无入站映射 = 预期不可达**，
`docs/decisions.md` D75）。

### 3.5 墙五：出口策略会挡住私网/回环的发现源（除非显式开开关）

**事实**（Round 56 / D78 相关）：

- 生产默认**拒绝**解析到回环/私网/链路本地/保留段的发现地址（三条出站路径都受约束：
  members WS、register HTTP、enroll HTTP）。
- 私网部署的解法是环境变量 **`CMESH_ALLOW_PRIVATE_DISCOVERY=1`**
  （`internal/cli/discovery.go:132-133`）。放宽是**刻意收窄**的：私网/回环/链路本地放行，
  **保留段与文档段仍然拒绝**，**按名字的 `localhost` 仍然拒绝**。
- 它是**环境变量而不是 flag**，因为它必须对**每一个拨号锚点的命令**生效
  （join / msg / send-to / run / ping），而每个命令各自解析自己的 flag。

**⚠️ 但这个开关对「邀请式 join」不生效**（[实测]，详见 §7.5）：

```
$ export CMESH_ALLOW_PRIVATE_DISCOVERY=1
$ cmesh join --listen 127.0.0.1:0 --device-passphrase passw0rd --state m --timeout 5s \
      "cmesh://join?acct=…&disc=127.0.0.1%3A64866&k=…"
cmesh: bad invite: discovery: malformed endpoint: "127.0.0.1:64866"
```

**原因**（代码核实）：`discovery.DecodeInvite` 用的是**不可切换的**那个校验函数
（`internal/discovery/member.go:400` 调 `normalizeBaseURL(a)`，
而切换版是 `normalizeBaseURLWith(a, privateAllowed)`，`internal/discovery/client.go:1032-1039`）。
所以**邀请串里的私网/回环发现地址一律被拒**，与那个环境变量无关。

**⇒ 私网 / netns / 回环拓扑一律走凭证式 join**（凭证路径走
`NormalizeDiscoveryURLWith(addr, discoveryAllowPrivate())`，`internal/cli/join_cred.go:101`，
**是切换过的**）。值守在派私网拓扑的任务单时**必须给凭证，不要给 invite**。

**测试员自己怎么判断是不是被策略挡了**：报错长这样（原文，来自 `internal/discovery` 的出口策略）：

```
egress policy: 127.0.0.1:39711 resolved to 127.0.0.1, which is not a public address
```

注意「解析到」三个字——策略判的是**解析后**的地址，不是字面 IP。
而 invite 路径的报错长得**不一样**（`malformed endpoint`），别把两者混为一谈。


### 3.6 墙六：测试主机必须由网主指定

见 §1 的 D78 第 1 条。**值守该配合的是**：派单里写清「本次可用的主机是 X（IP / SSH 别名）」，
不要让测试员自己找。

---

## 4. 易踩的坑清单

> 这一节每一条都对应**已经真实发生过的**一次失败，不是假想。

### 4.1 flag 顺序：Go 的 `flag` 在第一个位置参数处停止

**机制**（[实测]：用最小复现程序验证）：

```
go run m.go DEV --text hi   → text=""   NArg=3  args=[DEV --text hi]   ← flag 被吞成位置参数
go run m.go --text hi DEV   → text="hi" NArg=1  args=[DEV]             ← 正确
```

**产品的写法因此是「deviceID 放最后」**：

| 命令 | 正确写法 | 错误写法 | 错误时的退出码 | [实测] 错误写法的原文 |
|---|---|---|---|---|
| `join`（**邀请式**） | `cmesh join --listen 0.0.0.0:7000 "<invite>"` | `cmesh join "<invite>" --listen 0.0.0.0:7000` | **2** | `usage: cmesh join [flags] <invite-string> \| cmesh join --cred <credential> (the invite goes last: flag parsing stops at the first positional argument)` |
| `msg` | `cmesh msg --text "hi" <deviceID>` | `cmesh msg <deviceID> --text "hi"` | **2** | `usage: cmesh msg [flags] <deviceID> (device ID goes last)` |
| `send-to` | `cmesh send-to --file PATH <deviceID>` | `cmesh send-to <deviceID> --file PATH` | **2** | `usage: cmesh send-to [flags] --file PATH <deviceID> (the device ID goes last)` |
| `mesh ping` | `cmesh mesh ping --count 30 <deviceID>` | `cmesh mesh ping <deviceID> --count 30` | **2** | usage 错误 |
| `run` | `cmesh run <deviceID> @info`（动词在 deviceID 后） | `cmesh run @info <deviceID>` | **2** | `"@info" is not a valid device ID` |

> ⚠️ **`join --cred` 是例外**：凭证式的 `join` **没有位置参数**
> （`--cred` 与 invite 串互斥，`internal/cli/discovery.go:440-445`），
> 所以 **`join --cred "$CRED" --listen 0.0.0.0:7000` 是正确的**——
> [实测]：在真实锚点上跑完整流程（签发凭证 → `join --cred` → 入网成功 → `listening for direct links on …`），
> **rc 无误、正常入网**。把「`--cred` 后跟 `--listen` 被当位置参数」当成通用规则会误导测试员。
>
> oh-no 实踩过的两处不一致（`docs/ROUND-LOG.md` Round 38 的操作坑登记）：
> `msg -text` 在 deviceID **之前**、而 `send-to` 在**之后**——**两者都要求 deviceID 在最后**。
> `send-to` 的帮助文本已经写明「the device ID goes last」（`internal/cli/meshcmd.go:355`）。

**一个额外发现的缺口**（见 §7.5）：**邀请式的 `join` 在私网拓扑下根本走不通**——
`CMESH_ALLOW_PRIVATE_DISCOVERY=1` 对 invite 路径**不生效**。私网 / netns / 回环拓扑一律用凭证式 join。


### 4.2 环境变量

| 变量 | 作用 | 谁需要它 |
|---|---|---|
| `CMESH_PASSPHRASE` | 口令回退（优先级：flag > 本变量 > 交互提示，`internal/cli/mesh.go:44-57`）。**服务无 tty 时空口令会 EOF 退出** | 容器 / systemd / CI |
| `CMESH_ALLOW_PRIVATE_DISCOVERY=1` | 放行私网/回环/链路本地的**发现源**（§3.5） | 私网 / netns / loopback 拓扑 |

**口令长度**：设备与账号口令**至少 8 字符**（`cmesh init` 会拒更短的，实测 `passphrase must be at least 8 characters`）。

### 4.3 回环与 netns：无 `CAP_NET_ADMIN` 就做不了真 NAT

- 本产品的定位就是**没有 `CAP_NET_ADMIN`、没有 `/dev/net/tun`、没有入站端口**的环境
  （`docs/REQUIREMENTS.md` §1.2 与 `docs/research/userspace-netstack.md`）。
- 所以**在 netns 里搭真 NAT（veth/iptables MASQUERADE）需要额外权限**。
  没有 `CAP_NET_ADMIN` 的沙箱里只能做**回环等价形态**——**这时必须如实标注拓扑**，
  不要把回环数字写成 NAT 数字（kuku 在 Round 51/55 就是这么做的，结论可用，标注也清楚）。
- **回环形态下仍要验证的**：命令契约、退出码、输出格式、字节完整性、面板黑盒。
- **回环形态下验证不了的**（必须换环境或标「未验」）：NAT 方向性、hairpin、大文件公网吞吐。

### 4.4 Docker 拓扑：锚点**必须宣告私网地址**

**这是本轮最贵的一个坑**（`docs/decisions.md` D78 第 2 条）。

决定性 A/B（同一文件、同一路径、连续四次 3 MiB）：

| 锚点宣告地址 | 结果 |
|---|---|
| **私网** `10.0.0.14:18090`（容器直连，无 hairpin） | **4/4 成功，每次 0–1 秒** |
| **公网** `175.24.139.148:18090`（容器必须绕 hairpin） | 1 次挂（61s 超时），其余 23–79s |

**机制**：宣告公网地址时，容器的每个包都要出 eth0、过云 NAT、再回来——**hairpin 是一次真实的公网往返**，
而那条路径实测**在 ~7–9 Mbps 就开始丢 bulk UDP**（`docs/ROUND-LOG.md` Round 62）。成员流（小包、低速率）能活，
3 MiB 的批量传输不能。

**曾经被这个伪影带偏的结论**（记录下来避免重犯）：
「≥256 KiB 的文件经中转会挂死」「Reno 拥塞窗口下限」「客户端 UDP 校验和卸载故障」
——三个解释**全被推翻**。真因是 hairpin。

**结论**：「中转大文件会挂」**不是缺陷**。真机重测：44 B / 64 K / 256 K / 1 MiB 全部 `receiver verified`，
3 MiB 22s `receiver verified`、sha256 逐字节匹配。

### 4.5 容器要 `--platform linux/amd64`

容器里跑**发布件**时必须显式指定平台，否则会拉到 arm64 镜像或在多架构环境下行为不一致：

```bash
docker run --platform linux/amd64 ...
```

> 这条是**发布件在容器里复现**的前提：发布资产是按 `<os>-<arch>` 命名的
> （`cmesh-v1.0.0-rc2-linux-amd64`），装错架构的资产会在运行时才炸。
> 装好的二进制用 `cmesh version` 确认是 `linux/amd64` 那一版。

### 4.6 拉源码：`git fetch` 失败改用 codeload tarball

外部代理用 `git fetch` 拉仓库经常失败（GitHub 443 间歇超时）。**改用 codeload 的 tarball**：

```bash
# 不用 git fetch（443 间歇超时）
curl -fsSL -o cm.tar.gz \
  "https://codeload.github.com/muzimu217/container-mesh/tar.gz/refs/heads/develop"
mkdir -p src && tar -xzf cm.tar.gz -C src --strip-components=1
```

拉下来后**必须核对 SHA**（`.team/certification.md` 里有当轮 tip），
并把 `git rev-parse HEAD`（或 tarball 的目录名）写进回报。

> 只跑「命令契约」类验收时，甚至**不需要源码**——只需要一个能跑的二进制。
> 源码只在需要读代码定位时才必要。

### 4.7 退出码不是 0 就是 1 的地方

| 退出码 | 含义 |
|---|---|
| **0** | 成功 |
| **1** | 运行时失败（网络不可达、不是成员、被撤销、校验不通过……） |
| **2** | **用法错误**（flag 拼错、缺参数、deviceID 不合法、参数越界） |

**用法错误与运行时失败的区分很重要**：rc=2 说明**命令写错了**，rc=1 说明**环境或状态不对**。
外部回报里把两者混在一起会让协调者误判成产品缺陷。

### 4.8 参数边界（会被拒，别当缺陷）

- `mesh ping --count` 必须在 **1..1000**（外 → rc=2）
- `mesh ping --interval` 最小 **100ms**（外 → rc=2）
- `mesh ping --timeout` 默认**按 count × interval 动态算**（15s 发现 + 采样窗口 + 每次 1s 回复余量），
  不要再用固定的 20s 去卡 `--count 1000`（那是旧版的口径，已被 oh-no 报出并修掉）。
- `cred create --max-devices` 必须为正。
- `join --timeout` 不得为负（**0 = 永远等**）。它**只约束等审批那一段**，审批落地即解除；
  成员进程是常驻的（Round 68 修掉的「10 分钟后自动退网」缺陷）。

### 4.9 别把「测量口径」当产品缺陷

两个已定案的判读口径：

| 现象 | 正解 | 出处 |
|---|---|---|
| 成员 kill -9 后，锚点日志里看不到下线记录 | **锚点默认日志级别是 Warn**，快速离线路径**根本不打日志**（那是 Sweep 路径，15s 一次）。**判据一律用面板的 `online` 计数** | Round 56 |
| 成员 RSS 读数 75–85 MB | 那是 **GC 之前的相位**（默认 GOGC 约 120s 才 GC 一次）。**判据用 post-GC 稳态**，或直接采 gctrace。实测 post-GC **12.0 MB ≤ 15 MB 目标 → 达标** | `docs/decisions.md` D74 |

### 4.10 公网上测吞吐要给足超时

R62 的一次自伤：4 MB / 16 MB 全报「FAIL」，实际是**自己的 250 秒超时**——单独跑 4 MB 只要 **6.3 秒**。
**小文件在公网上不慢，大文件慢是字节多，不是握手慢**。测吞吐必须给足超时，
否则会把超时误判成缺陷。

### 4.11 公网 UDP 的物理天花板

真实公网 UDP 在 **~7–9 Mbps** 开始丢包（裸 UDP 探针测的，与本仓代码无关）。
**P-3 的 200 MiB/s 在公网口径下不可能达到**（那需要 1.6 Gbps）。
中转路径的吞吐按「实际带宽可达」标注，不按 P-3 卡（`docs/decisions.md` D73）。

---

## 5. 可复制的命令模板

> **通用约定**
>
> - 变量先设好，后面直接抄。
> - 退出码用 `; echo "rc=$?"` 取。
> - 期望输出只列**必须出现的关键片段**（用 `grep -F` 就能判），不是完整输出。
> - 所有命令**不写死主机名**——用变量。

```bash
# ── 角色与地址 ────────────────────────────────────────────────
export ANCHOR_STATE=/var/lib/cmesh          # 锚点的 state（名册在这里）
export ANCHOR_ADDR=203.0.113.10:18090       # 锚点可达地址（host:port）
export ANCHOR_PUB=""                        # 账号公钥（值守给，base64 或 hex 都收）
export ANCHOR_ID=""                         # 锚点的 deviceID（中转 join 需要）
export PASS='<至少 8 字符的口令>'
export MY_STATE=/tmp/member-state           # 成员设备自己的 state
export CRED=""                              # 锚点签发的凭证（值守给）
export CRED_ID=""                           # 凭证 ID（吊销用）
export PEER_ID=""                           # 对端 deviceID

# 私网 / 回环 / netns 拓扑才需要（每一条拨号锚点的命令都要带）
# export CMESH_ALLOW_PRIVATE_DISCOVERY=1

# 容器 / systemd / CI 才需要（否则会 EOF）
# export CMESH_PASSPHRASE="$PASS"
```

### T1. 锚点上线（值守在锚点跑）

```bash
cmesh serve-discovery \
  --state "$ANCHOR_STATE" \
  --addr :18090 \
  --account-pub "$ANCHOR_PUB" \
  --announce "$ANCHOR_ADDR" \
  --relay-trunk \
  --panel \
  > /tmp/anchor.log 2>&1 &
```

- **期望退出码**：常驻进程（不退出）。
- **期望输出关键片段**（stderr）：
  ```
  relay trunk: ON — the relay protocol shares the direct-link port (UDP ...)
  ```
  没有 `--relay-trunk` 时必须是：
  ```
  relay trunk: off (pass --relay-trunk to carry relays between members)
  ```
- **反向检查**：`curl -sf http://<host>:<port>/healthz` → 200。

### T2. 一条命令入网（凭证式，外部代理跑）

```bash
cmesh join --cred "$CRED" --state "$MY_STATE" --device-passphrase "$PASS" \
  --relay-trunk "$ANCHOR_ADDR" --relay-trunk-id "$ANCHOR_ID" \
  > /tmp/join.log 2>&1 &
sleep 5
```

- **期望退出码**：常驻进程（不退出）。若要一次性验证入网成功，加 `--once`（入网即退，退出码 0）。
- **期望输出关键片段**（stderr）：
  ```
  created device identity <deviceID>
  enrolled as device <deviceID>
  Enrolled with a team credential — no approval needed.
  approved: this device is now a member
  ```
  （`created device identity` 只在**首次**入网时出现——第二次入网时该目录已有 `device.json`。）
- **失败时的三种典型原文**：
  ```
  could not enroll at the discovery node: <原因>
  enrollment refused: credential quota exhausted: N of M devices already joined with it
  could not enroll at the discovery node: 127.0.0.1:PORT: unreadable answer (HTTP 404)
  ```
  最后一条 = **锚点没带 `--account-pub`**（enroll 端点根本没挂载）→ 找值守，不是产品错。

**邀请式 join（仅公网拓扑）**：

```bash
cmesh join --listen 0.0.0.0:7000 --state "$MY_STATE" --device-passphrase "$PASS" "<invite>"
```

- **期望退出码**：0（打印 `PUBKEY` 后等待批准）。
- ⚠️ **邀请串必须放最后**（§4.1）；**私网拓扑下这条路走不通**（§7.5 N-1）。

### T3. 成员视图（`status`）

```bash
cmesh status --state "$MY_STATE" --device-passphrase "$PASS"
echo "rc=$?"
```

- **期望退出码**：0。
- **期望输出关键片段**：
  ```
  account: <accountID>  view: v<N>  online: <n>/<m>
    <deviceID>      online   reachability=unknown endpoints=...
  ```
  **注意**：**没有 `--probe` 时 `reachability` 必须是 `unknown`**（`internal/cli/status.go:204-206`
  ——发现层只证明成员资格与端点候选，不证明可拨）。写成 `direct` 才是伪造。

### T4. `status --probe`（带真实传输证据）

```bash
cmesh status --state "$MY_STATE" --device-passphrase "$PASS" --probe "$PEER_ID"
```

- **期望退出码**：0。
- **期望输出关键片段**：该成员那行 `reachability=direct`（直连可达）或 `reachability=relay`（经干道）。
- **失败时**：`reachability=degraded` + `probe_error=<原因>`。

### T5. `mesh ping`（直连与中转）

```bash
# 直连
cmesh mesh ping --count 30 --state "$MY_STATE" --device-passphrase "$PASS" "$PEER_ID"
echo "rc=$?"

# 中转（纯出站对纯出站）
cmesh mesh ping --count 3 --state "$MY_STATE" --device-passphrase "$PASS" "$PEER_ID"
```

- **期望退出码**：0。
- **期望输出关键片段**（直连）：
  ```
  --- <deviceID>: 30/30 pings, lost 0 (0.0%), p50 0.xxxms p95 0.xxxms, link=direct
  ```
- **期望输出关键片段**（中转）——**这一行是中转干道的判定钥匙**：
  ```
  --- <deviceID>: 3/3 pings, lost 0 (0.0%), p50 xx.xxxms p95 xx.xxxms, link=relay via=<锚点deviceID>
  ```
- **注意**：p95 ≥ 5ms 只会打一条 stderr 提示（`internal/cli/meshcmd.go:491-493`），
  **不是失败**——P-1 的 5ms 门槛只对同机链路有意义。

### T6. `msg`

```bash
cmesh msg --text "hello 网格" --state "$MY_STATE" --device-passphrase "$PASS" "$PEER_ID"
echo "rc=$?"
```

- **期望退出码**：0。
- **期望输出关键片段**（发送端 stderr）：
  ```
  delivered 1 message(s) to <deviceID>
  ```
- **对端 join 进程的 stderr**：
  ```
  📩 from <deviceID>: hello 网格
  ```
- **中文与多行**必须逐字节一致。

### T7. `send-to`

```bash
head -c 1048576 /dev/urandom > /tmp/f.bin
cmesh send-to --file /tmp/f.bin --state "$MY_STATE" --device-passphrase "$PASS" "$PEER_ID"
echo "rc=$?"
```

- **期望退出码**：0。
- **期望输出关键片段**（发送端 stderr）：
  ```
  sent f.bin (1048576 bytes) to <deviceID>
    sha256 <hex> — receiver verified
  ```
- **对端 join 进程的 stderr**：
  ```
  📬 from <deviceID>: /…/inbox/f.bin → <path> (sha256 …, 1048576 bytes)
  ```
- **字节完整性判据**：对端落盘文件与源文件 **sha256 逐字节相等**（`sha256sum` 两边对拍）。
- **中转场景**：文件 ≥1 MiB 也必须通过（曾经「>1 MiB 经中转必失败」是记录上限导致，已修）。

### T8. `run`（内置只读动词）

```bash
cmesh run --state "$MY_STATE" --device-passphrase "$PASS" "$PEER_ID" @info
echo "rc=$?"

cmesh run --state "$MY_STATE" --device-passphrase "$PASS" "$PEER_ID" @cat /etc/hostname
```

- **期望退出码**：0。
- **期望输出关键片段**（`@info`）：
  ```
  hostname  <host>
  os       linux/amd64
  version  <cmesh version>
  go       go1.x
  ```
- **`@cat` 的字节判据**：对 4095 / 4096 / 4097 / 65536 / 1048576 B 逐个测，输出长度必须**精确等于**输入长度。
- **远端退出码透传**：远端动词失败时，请求方拿到**远端的**退出码（ssh 语义）。

### T9. `bench`

```bash
cmesh bench --size 4MB --state "$MY_STATE" --device-passphrase "$PASS" "$PEER_ID"
echo "rc=$?"
```

- **期望退出码**：0。
- **期望输出关键片段**：
  ```
  peer=<deviceID>
  direction=both size_each=4194304 sent=8388608 received=8388608
  duration=…s throughput_each=…MiB/s packets_lost=0
  ```
  **`sent` 必须等于 `received`**——不等就是字节完整性失败，不是「性能问题」。
- **非对齐尺寸**要另跑一轮（4095 / 4097 / 65537 / 1048577 / 33554431），
  断言 `sent == received` 且两端 sha256 一致。

### T10. 撤销拆流（值守在锚点跑；§3.1 说明为什么不能在成员设备上跑）

```bash
# 锚点：吊销整个凭证（级联踢出它带进来的全部设备）
cmesh cred revoke --state "$ANCHOR_STATE" --cred-id "$CRED_ID"
# NOTE: no --account-passphrase. The revocation acts on the ANCHOR's roster
# file, not on the account key — the code says so on purpose
# (internal/cli/cred.go), and the flag does not exist.
echo "rc=$?"
```

- **期望退出码**：0。
- **期望输出关键片段**（stderr）：
  ```
  credential <ID> revoked.
    N device(s) left the network:
      <deviceID>
    its id is on the revocation list: …
    the discovery node picks the change up from <path>/members.json within a second.
  ```
- **成员侧的观察**（外部代理跑）：被踢的成员下一次命令报
  `this device has been removed from this network (revoked by the account owner, or the approval never happened)`。

### T11. `cred list`（值守在锚点跑）

```bash
cmesh cred list --state "$ANCHOR_STATE"
# NOTE: no --account-passphrase either — the list reads the roster file.
echo "rc=$?"
```

- **期望退出码**：0。
- **期望输出关键片段**（stderr）：
  ```
  credentials in <path>/members.json
    <credID>   members=2   quota=10  expires=2027-…Z  valid
  revoked credentials in <path>/members.json
    <credID>   revoked (no device can enrol with it)
  ```
- **在成员设备上跑**必然是 rc=1 + §3.1 那句指路文本——**这不是失败项**。

### T12. 面板黑盒（外部代理跑，令牌由值守给）

```bash
export PANEL=http://<anchor-host>:<port>
export TOK='<面板令牌>'

curl -s -o /dev/null -w '%{http_code}\n' "$PANEL/panel"                       # 期望 308
curl -s -o /dev/null -w '%{http_code}\n' "$PANEL/panel/"                      # 期望 200
curl -s -o /dev/null -w '%{http_code}\n' "$PANEL/api/mesh"                    # 期望 401（无令牌）
curl -s -o /dev/null -w '%{http_code}\n' "$PANEL/api/mesh?token=$TOK"       # 期望 401（查询串不算）
curl -s -o /dev/null -w '%{http_code}\n' -H "X-Panel-Token: $TOK" "$PANEL/api/mesh"  # 期望 200
```

- **期望退出码**：curl 本身 0；看 `-w` 打印的 HTTP 码。
- **期望输出关键片段**（最后一个请求的 body）：
  ```json
  {"account_id":"…","version":7,"summary":{"members":3,"online":2},"members":[…]}
  ```
- **308 必须带 `Cache-Control: no-store`**：否则浏览器缓存过的 308 会让「撤掉重定向看红」读出假数据。

### T13. systemd（外部代理跑，需 root）

```bash
sudo systemctl enable --now cmesh-discovery.service
systemctl is-active cmesh-discovery.service          # 期望 active
systemctl show -p ExecMainStatus cmesh-discovery.service
sudo kill -TERM "$(systemctl show -p MainPID --value cmesh-discovery.service)"
sleep 2; systemctl show -p ExecMainStatus cmesh-discovery.service   # 期望 0（不是 143）
sudo kill -9 "$(systemctl show -p MainPID --value cmesh-discovery.service)"
sleep 6; systemctl is-active cmesh-discovery.service                # 期望 active（自动拉起）
```

- **期望退出码**：命令本身 0。
- **期望输出关键片段**：
  ```
  ExecMainStatus=0
  ```
- **`--account-pub` 必须在 cmdline 里**（否则 `/mesh/enroll` 根本不挂载，凭证入网不可用）：
  ```bash
  tr '\0' ' ' < /proc/$(systemctl show -p MainPID --value cmesh-discovery.service)/cmdline
  ```
  期望看到 `--account-pub <hex-or-b64>`。

### T14. 安装与校验（外部代理跑）

```bash
curl -fsSLO "https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc2/cmesh-v1.0.0-rc2-linux-amd64"
sha256sum -c SHA256SUMS --ignore-missing 2>/dev/null | grep 'linux-amd64: OK'   # 期望有一行 OK
cmesh verify --file ./cmesh-v1.0.0-rc2-linux-amd64 --sha256 <期望的 hex>       # 期望 rc=0
# 篡改后必须被拒
printf 'x' | dd of=./cmesh-v1.0.0-rc2-linux-amd64 bs=1 seek=100 conv=notrunc 2>/dev/null
cmesh verify --file ./cmesh-v1.0.0-rc2-linux-amd64 --sha256 <期望的 hex>; echo "rc=$?"   # 期望 rc=1
```

- **期望退出码**：匹配 0 / 被篡改 **1**（且输出含 `does NOT match the published digest`）。
- **注意**：`--ignore-missing` 会**掩盖「清单承诺但文件不存在」**——必须确认**自己那行**显示 `OK`。

### T15. Release 资产完整性（外部代理跑）

```bash
gh release view v1.0.0-rc2 --json assets -q '.assets[].name' | sort > /tmp/assets.txt
curl -fsSL "https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc2/SHA256SUMS" \
  | awk '{print $2}' | sed 's/^\*//' | sort > /tmp/sums.txt
diff /tmp/assets.txt /tmp/sums.txt && echo "清单与资产一一对应"
```

- **期望退出码**：0（无 diff）。
- **期望输出关键片段**：`清单与资产一一对应`。
- **已知**：rc1 曾是「15 行清单对 10 个资产、7 行悬空」，`--ignore-missing` 恰好跳过它们 →
  「校验通过」是假象。**rc2 才是完整替代**。

---

## 6. 证据格式规范

### 6.1 一个 PASS 要带什么

每条 PASS **必须**带这四样，缺一不可：

| # | 内容 | 说明 |
|---|---|---|
| 1 | **完整命令原文** | 包含变量展开后的真实值或「`$VAR` 已在环境里定义」的声明。**不能**只写「跑了 ping」。 |
| 2 | **退出码** | `rc=0` / `rc=1` / `rc=2` 等。**rc=2 是用法错误，要单独归类**，不与运行时失败混在一起。 |
| 3 | **输出关键片段** | 判定所依赖的那几行（§5 每个模板都给了「必须出现的片段」）。不要贴 500 行日志。 |
| 4 | **环境与拓扑** | 机器、系统、架构、网络形态（公网 / 私网 / netns / 回环）、被测 SHA。 |

**加分项**（有就更好）：

- 完整 stdout/stderr 的**首 20 行与末 20 行**（中间可省略，但**不许**只给末 20 行）。
- 拓扑图或 `ip route` / `ip addr` 的关键几行。
- 重复次数（`ping --count 30` 是 30 次采样，单次成功不作数）。

### 6.2 报告格式（照抄这个骨架）

```
### [矩阵编号] <能力名> — PASS / FAIL / 未验

- 环境：<机器 / 系统 / 架构>，拓扑：<公网|私网|netns|回环>
- 被测 SHA：<sha>
- 命令：
      <命令原文>
- 退出码：<rc>
- 输出关键片段：
      <必须出现的那几行>
- 判定：<为什么这一段足以判定>
- 备注：<环境限制 / 未验的部分 / 与上一轮的差异>
```

### 6.3 「未验」怎么写（而不是写成「不适用」）

**「不适用」是错的**，它把「我没测」伪装成「这里没东西可测」，会让缺口永远消失。
正确写法是 **「未验」+ 缺什么 + 需要谁配合**。

| 写法 | 含义 | 是否接受 |
|---|---|---|
| `PASS` | 真跑了，判据达成 | ✅ |
| `FAIL` | 真跑了，判据没达成 | ✅ |
| `未验 — 缺环境：<具体缺什么>` | 跑不了，因为环境/权限不具备 | ✅ **正确** |
| `未验 — 需网主授权：<需要什么>` | 跑不了，因为缺授权 | ✅ **正确** |
| `未验 — 缺值守配合：<需要值守给什么>` | 跑不了，因为缺前置输入 | ✅ **正确** |
| `不适用` | ❌ **不接受** | ❌ |
| （不写） | ❌ **不接受**——静默让人无法区分「没做」和「做不了」 | ❌ |

**硬规矩**：**被环境卡住就直接说卡点，不要静默**。
kuku / netns 曾连续多轮静默 50 h+，协调者无法区分「你没做」和「你做不了」——
最后只能按失联结案、任务永久改派（`docs/ROUND-LOG.md` Round 69）。

### 6.4 三态的处置

| 状态 | 处置 |
|---|---|
| PASS | 记账，标被测 SHA |
| FAIL | **先自己复核**是不是 §4 的坑（flag 顺序 / 环境变量 / 拓扑伪影 / 测量口径），再上报。**上报必须带 §6.2 的完整格式** |
| 未验 | 写清缺什么 + 需要谁配合，**不阻塞其它项的回报** |

---

## 7. 本轮暴露的缺陷与已修项清单

> 来源：`docs/ROUND-LOG.md`（Round 8–70）与 `docs/decisions.md`（D73–D78）。
> **判据**分三类：
>
> - **产品缺陷** = 产品行为与自己的契约/需求不符（文档写了、代码没做，或代码做错了）。
> - **测试拓扑伪影** = 现象由测试环境的构造方式造成，换个拓扑就没了。
> - **环境限制** = 现象由沙箱/网络/权限的客观边界造成，产品无可改进空间。

### 7.1 产品缺陷（已修）

| # | 现象 | 判据 | 修法 | 出处 |
|---|---|---|---|---|
| B-1 | 委派成员能入网、在名册，**谁都拨不通** | 「能入网」与「可拨」是两条独立契约（R-1.1 / R-3.1），前者成立不推出后者 | 用快照携带的委派记录验签 | Round 60 |
| B-2 | `--endpoint host:0` 被原样公告，锚点判畸形 | 公告的端口必须是**实际监听**的端口 | `resolvePortZeroEndpoints` | Round 60 |
| B-3 | 凭证设备第二条命令起全废（`saved invite is malformed`） | 一条命令入网的产品形态要求**后续所有命令都能跑** | 配置改存派生字段，旧格式回退 | Round 60 |
| D-7 | 跑一次 `mesh ping` 后本机 30s 不可被直连 | 「谁在公告」必须唯一（D-10 精神） | `NoAnnounce` 视图模式 + 空端点不覆盖已公告端点 | Round 10 |
| F-1 | 一次性命令后被用成员的 anchor 推送速率 **158 B/15s → 15.8 MB/15s 且无界** | 关闭的 channel **永远可读** → 旧订阅者立即永久触发 → 热循环 | 消费侧判 `!ok` 退出（不改 `Subscribe` 语义） | Round 49，四方独立验证闭环 |
| — | 多端点 fallback **整体失效** | quic-go 的 single-use Transport：一次拨号失败后 socket 已关，后续端点全在死 socket 上 | 每次尝试单独 bind 一个 socket | Round 50 |
| — | `bench` 在真实公网上间歇报 `invalid bench frame size` | 读超时落在帧中间，重试从帧中间当新帧头 | 帧读取器带跨超时的部分字节累积 | Round 60 |
| — | `isRateLimited` 拿错误文本里的「429」判定限流 | 节点的**端口号**里含 429 就被误判 → 入网悄悄慢 3 倍 | 判定改从 HTTP 状态码取，文本只作兜底 | Round 61 |
| — | `join --timeout` 实为**整个成员进程**的期限 → 默认 10 分钟后成员自动退网 | 帮助文本写的是「等审批的期限」 | 超时只约束等审批那一段 | Round 61 |
| — | 成员证书过期 = **静默掉线**（无错误、无续期） | 入网即常驻（D77）：成员不该因为时间流逝消失 | 成员自带续期循环（凭证剩余寿命 1/4 处，间隔限 1h–30d） | Round 67 |
| — | `cred revoke` 先 `LoadMembers` 把 ENOENT 上抛 → **新装锚点**上预吊销执行不了 | 「泄漏但还没人用」恰恰最常发生在早期 | 名册缺失视为空名册（`LoadMembersOrEmpty`） | Round 69 |
| — | `cred list` **不显示吊销列表** | 运维没有任何 CLI 手段确认吊销了什么 | list 末尾追加吊销一节 | Round 69 |
| — | 手写名册 `"revoked_creds": []` 让**所有** cred 命令不可用 | 人写「没有吊销」的直觉写法不该废掉整个名册 | 空的数组被修复成空对象 | Round 69 |
| — | **吊销会被锚点自己的下一次保存抹掉**（安全缺陷） | root 写的 0600 文件锚点的非特权用户读不了 → 热重载失败 → 写回时抹掉吊销 → 被吊销的凭证又能入网 | 新文件继承目录属主 + 保存时合并文件里的吊销（只增不减） | Round 68 |
| — | 中转**端到点从未到达请求方** | `changed` 的比较写在写入之前 → 永远说「没变」→ 从不推视图 | 端点纳入比较、写入挪到比较之后 | Round 61 |
| — | 半关闭被当成整流结束 → **投递回执在中转回程上被丢** | 任一方向结束就拆流，会把还在路上的回执一起关掉 | 等两个方向都结束；读方向 EOF 只半关 | Round 61 |
| — | 修复上一条引入的回归：**配额槽永久泄漏**，干道 20 次后彻底堵死 | 单测测不出「流永不结束」 | 目标处理完就半关自己的会话 | Round 61 |
| — | 撤销/超限**没有真正掐断流量** | 礼貌 FIN 可以被无视 | 新增可选 `sessionAborter`（`CancelRead/CancelWrite`），正常收尾半关、强制拆除才 abort | Round 61 |
| — | 经中转的大文件必失败（`record too large`） | 1 MiB 分块封签后 1.4 MB > 记录上限 | 写侧按记录上限拆分 | Round 61 |
| — | **假投递回执**（发送端报「已投递」，目标根本没收到） | 把任何读错误都当正常半关 | 区分「干净半关」与「真失败」，失败回 `err: <原因>` | Round 61 |
| — | joiner 表竞态 → 目标重连后**中转永久失效**（只有重启锚点才恢复） | `Remove(id)` 无条件 delete，旧连接的清理把新 joiner 一起删 | `Remove` 改为**按身份检查** | Round 70 |
| — | 速率配额变成**文件大小上限**（49 MiB 过 / 50 MiB 挂） | P-7 是**速率**（≤50 MiB/s），实现按固定一秒窗口计数 | 改为令牌桶 | Round 70 |
| — | 多中转方的兜底链**只有一跳有效** | 「这个中转方够不着那个目标」是**本地状况**（可回退），与「对方不是成员」（判决）被塞进同一个类 | 新增 `RelayClassUnavailable` → `ErrRelayUnavailable`（可回退） | Round 70 |
| — | `cmesh relay` SIGTERM 未接线优雅停止（exit 143、6ms 硬死） | 库层 `Server.Shutdown` 已实现且有测试，CLI 未接线 | `signal.NotifyContext` + `srv.Shutdown(10s)` | Round 45（K-1） |
| — | 安装器的版本目录是 **0700** → systemd 以 `User=cmesh` 跑**官方装的二进制**会 Permission denied | unit 的 `User=` 与安装器的目录模式互相矛盾 | 提交前把暂存目录放宽到 0755 | Round 57 |
| — | systemd unit **五处缺口** | 缺 `--account-pub` → **入网端点根本不挂载**（凭证入网在旧 unit 上是真的死的） | 补 `--account-pub` / `StateDirectory` / `TimeoutStopSec` / 去掉 `EnvironmentFile=-` 的 `-` / 显式 `KillSignal` | Round 51 |
| — | `packaging/install_test.sh` fixture 硬编码 darwin-arm64 → linux/amd64 必 rc=1 | 测试装置缺陷，不是产品缺陷 | fixture 按 `uname` 解析平台，并接入 CI | Round 38（F-1） |
| — | `e2e 第 8 节依赖 mkfifo` → 沙箱 seccomp 拦掉 → 每个容器化代理跑不了完整 CI 路线 | 用失败的 `mkfifo` 塞进 PATH，脚本里 shell 建**普通文件**，重定向立刻 EOF | 改用**普通管道** | Round 59 |
| — | 出口策略只实现了一半 → **SSRF 形态** | 字面 IP 检查在，**解析后**地址无人复核（主机名可穿透） | 三条出站路径全补（members WS / register HTTP / enroll HTTP），用 `Dialer.Control` 在 DNS 后连接前判定 | Round 51–53 |
| — | `announce` 侧与配置文件读的是**两个不同的端点列表** → 每个一次性命令都 announce `:0` → 成员在所有人视图里短暂离线 | 「保存什么」必须等于「公告什么」 | 配置文件存**解析后**的列表 | Round 55 |

### 7.2 测试拓扑伪影（不是缺陷）

| # | 现象 | 判据 | 结论 | 出处 |
|---|---|---|---|---|
| T-1 | 「≥256 KiB 的文件经中转会挂死」 | 同一台机直连 3 MiB 只要 4.7 秒；换主机后 **44 B/64 K/256 K/1 MiB 全部通过，3 MiB 22s 通过** | **不是阈值问题，是测试拓扑的 hairpin 伪影**。决定性 A/B：私网宣告 **4/4 成功**，公网宣告 **1 挂 3 过** | D78 第 2 条 |
| T-2 | 「客户端 UDP 校验和卸载故障」 | 关掉 `rx`/`gro` **没有修复**；后来发现是**读错了 `/proc/net/dev` 的列**（第 2 列是 `rx_packets`，第 3 列才是 `rx_errs`） | 容器的真实接收错误是 **0**。推翻 | ROUND-LOG |
| T-3 | 「GSO 超级包超 MTU 被丢」 | 关掉 GSO 后照样抓到 20480 字节 | 那只是 tcpdump 在 `-i any` 上看到的**分段前形态**，上线仍是 1500 字节包 | ROUND-LOG |
| T-4 | 「Reno 拥塞窗口下限导致大文件挂」 | 把窗口从默认（流 512 KiB / 连接 768 KiB）提到流 2 MiB / 连接 16 MiB，**没有修复挂死** | 不是根因（但默认值对中转记录确实太小，改动仍保留） | ROUND-LOG |
| T-5 | 「锚点 → 纯出站成员 `network is unreachable`」 | 私网端点公告 + **无入站映射** = 物理边界；改由另一台成员发起就 10/10 通 | **预期不可达**，不是缺陷 | **D75** |
| T-6 | 「安全组挡住所有入站 UDP」 | 探针用的是 4500/39200（**没开的端口**）；换到 18090 就收到 UDP | 测错了端口。网主早开过 18090 | Round 60 |
| T-7 | 「成员 RSS 75–85 MB，超 15 MB 目标」 | 那是 **GC 之前的相位**；post-GC 实测 **12.0 MB** | 判据用 post-GC 稳态 → **达标** | **D74** |
| T-8 | 「kill -9 后锚点日志没有下线记录」 | 锚点默认日志级别 **Warn**，快速离线路径**不打日志** | 判据改用**面板 online 计数**；实测 HEAD 0.1s / 历史 SHA 0.2s | Round 56 |
| T-9 | 「4 MB/16 MB bench 全 FAIL」 | 是**自己的 250 秒超时**；单独跑 4 MB 只要 6.3 秒 | 测吞吐要给足超时 | Round 62 |
| T-10 | 「`account create` 把 account.json 落在子目录」 | `account create` 写的就是 `<state>/account.json`；对方把不同命令的 `--state` 指向了不同目录 | **用法错误**，不是产品缺陷 | Round 49 续二 |

### 7.3 环境限制（不是缺陷，如实标「未验」）

| # | 限制 | 判据 | 影响 | 出处 |
|---|---|---|---|---|
| E-1 | **reboot 恢复**未验 | 需要重启生产服务器 | F8 标「未验 — 需网主授权」 | Round 37 / DEV-KPI |
| E-2 | **跨云 UDP 被两边安全组全封** | 175 上 tcpdump 抓到 0 个来自对端的包 | 只能走 UDP-over-TCP 隧道，RTT 含隧道开销 | Round 62 |
| E-3 | **公网 UDP 在 ~7–9 Mbps 开始丢包** | 裸 UDP 探针（不经本仓代码）+ 逐层差分（`Ip.InReceives` → `Ip.InDelivers` → `Udp.InDatagrams`）两套独立探针数据一致 | P-3 的 200 MiB/s 在公网口径下**物理不可能** | Round 62 |
| E-4 | **hub 公网出口带宽 ≈5.5 Mbps** | 与本仓无关的 HTTPS ranged download 对照，三次干净复现 | 中转吞吐按「实际带宽可达」标注，不按 P-3 卡 | Round 59 / D73 |
| E-5 | **无 root / 无 netns / 无 systemd** 的沙箱 | 外部代理如实申报 | 只能做回环等价形态；NAT 方向性、systemd 项标「未验」 | Round 38 |
| E-6 | **mkfifo 被沙箱 seccomp 拦**（EPERM） | kuku 原始环境 | 曾使 e2e 变成 42/1；已用管道替代修复 | Round 51 / Round 59 |
| E-7 | **`windows/arm64` 资产完全不存在** | `gh release view` 实测 10 个资产、矩阵需 20 | 平台矩阵标「未验」 | Round 50 |
| E-8 | **无公网锚点**（部分外部代理的环境） | oh-no 明确申报 | 「register 负向在真公网 IP 正向下」这条**未测** | Round 55 |
| E-9 | **quic-go 无每流重传计数**的说法 | 性能代理推翻：暴露的是**每连接**计数（`ConnectionStats().PacketsLost` + `Tracer.LostPacket`） | 计数是**丢包数**不是「重传数」，字段已改名 `PacketsLost` | Round 57 / DEV-KPI |
| E-10 | **跨账号中转判据缺失** | 视图缺每成员的账号归属 | 跨账号中转标「未验 / 未实现」 | Round 61 补记 / Round 70 |

### 7.4 「判据用错」类（历史上最常见的一类误报）

这一类单独列，因为它**最费时间**：现象是真的，但根因是**测量装置**错了。

| # | 上报的现象 | 正确的判据 | 出处 |
|---|---|---|---|
| M-1 | 「凭证成员 kill -9 后 70–90s 才下线」 | **面板 online 计数**（不是锚点日志）；按此判，实测 **0.1–0.2s** | Round 56 |
| M-2 | 「e2e 第 8 节失败」 | 是 `mkfifo` 被拦 → 脚本用普通文件重定向 → 第二条消息根本没发 | Round 59 |
| M-3 | 「安全组挡住所有入站 UDP」 | 先**换端口**再下结论 | Round 60 |
| M-4 | 「RSS 未达标」 | 先分清 **pre-GC / post-GC 相位** | D74 |
| M-5 | 「大文件经中转挂死」 | 先看**是握手层还是传输层**（「read verdict: deadline exceeded」指向传输，实际原因在握手） | ROUND-LOG 教训② |

### 7.5 本轮整理时新发现的缺口（**已修 —— 验收时不必再绕开**）

> 这一节是**写这份清单时现场实测出来的**，不在任何历史轮次记录里。
> 两条都曾是真缺陷，**但它们在 Round 104 之前已经被修掉了**
> —— **下面保留原文，是因为「修好了」这句话本身需要有据可查。**
>
> ★ **为什么保留这一节而不是删掉**：一份验收清单里「曾经要绕开的地方」，
> **如果连同绕开方式一起删掉，下一个测试员会重新踩一遍**，
> 而踩的人不会知道这条路曾经被标过「已修」。

| # | 现象 | 判据 | 影响 | 现在的状态 |
|---|---|---|---|---|
| **N-1** | **`CMESH_ALLOW_PRIVATE_DISCOVERY=1` 对邀请式 join 不生效** | 开关只在 `normalizeBaseURLWith` 这条**可切换**的路径上生效（`internal/discovery/client.go:1039`）。`DecodeInvite` 调的是**不可切换**的 `normalizeBaseURL`（`internal/discovery/member.go:400`）→ 邀请串里的私网/回环发现地址**一律被拒**，与开关无关。[实测]：开关已 export 的情况下 `join "<invite>"` 仍报 `bad invite: discovery: malformed endpoint: "127.0.0.1:64866"` | **私网部署走邀请式 join 走不通**。而凭证路径走的是切换版（`internal/cli/join_cred.go:101`）→ **凭证式正常** | **✅ 已修**：`DecodeInvite` 现在走 `normalizeBaseURLWith(a, privateAllowed)`（`internal/discovery/member.go:428`）—— **邀请式 join 与凭证式 join 现在走同一条可切换的路径**。<br>**守卫**：`internal/discovery/invite_private_test.go`（4 条）+ `internal/discovery/private_discovery_test.go`（5 条）<br>**⇒ 私网 / netns / 回环拓扑现在两条路径都能用，不再需要「一律用 `join --cred`」** |
| **N-2** | **`cmesh invite` 生成邀请串时不校验发现地址** | `runInvite`（`internal/cli/discovery.go:211-217`）只检查 `--disc` 非空，**不**做 `normalizeBaseURL` 校验 → 它能生成一个**自己 join 不了**的邀请串（私网地址）。[实测]：`invite --disc 127.0.0.1:PORT` 正常打印，但随后 `join` 该 invite 报 `malformed endpoint` | 邀请串**在生成侧通过、在使用侧被拒**，报错信息指向「邀请串坏了」而不是「这个地址不被允许」——排障方向被带偏 | **✅ 已修**：`runInvite` 在打印邀请串**之前**就校验地址（`internal/cli/discovery.go` 的 "The addresses are VALIDATED before the invite is printed" 段）—— **它生不出一个自己 join 不了的邀请串**。<br>**⇒ 「先自检地址是否可达」这条绕开方式不再需要** |

**为什么这两条值得单列**：它们是「**结构上够不到**」家族的新成员——
和 §3.1（名册只在锚点）、§3.4（锚点不能主动发起）同类：
**能力存在，但某条路径上够不到，且报错不指向真正的解法**。

**判据写法**：这类问题的特征是「同一份配置，生成侧接受、使用侧拒绝」。
遇到「我生成的东西怎么用不了」，先想这条，而不是怀疑命令写错了。

---

## 8. 给外部测试员的开工信（可直接复制发出）

```
本轮复测对象：container-mesh M4（可靠网），被测 SHA = <sha>。

【先做这三件事，否则你会卡住】
1. 取环境变量：CMESH_PASSPHRASE（≥8 字符口令）。私网/netns/回环拓扑再加
   CMESH_ALLOW_PRIVATE_DISCOVERY=1（每一条拨号锚点的命令都要带）。
2. 向值守要三样东西：① 锚点签发的凭证 cmesh1.…（附凭证 ID）② 锚点的 --account-pub
   ③ 锚点的 --relay-trunk-id（deviceID）。没有①你连网都进不去。
3. 拉源码用 codeload tarball（git fetch 会间歇超时）：
   curl -fsSL -o cm.tar.gz "https://codeload.github.com/muzimu217/container-mesh/tar.gz/refs/heads/develop"
   核对 SHA 与本单一致。

【flag 顺序】deviceID 一律放最后：msg/send-to/mesh ping 都是 `… --flag v <deviceID>`。
位置参数放前面会被 Go 的 flag 解析吞掉（rc=2）。

【Docker 拓扑】锚点必须 --announce 私网地址（如 10.0.0.14:18090）。
宣告公网地址会让流量绕云 NAT hairpin，bulk UDP 会大量丢失 → 假的「中转挂死」。
容器要 --platform linux/amd64。

【做不了就直说】缺环境/缺授权就写「未验 — 缺 X，需要 Y」，不要静默，也不要写成「不适用」。
静默会让协调者无法区分「你没做」和「你做不了」。

【回报格式】每条 PASS 必带：完整命令原文 / 退出码 / 判定所依赖的输出片段 / 环境与拓扑 / 被测 SHA。
rc=2 是用法错误（命令写错了），rc=1 是运行时失败（环境或状态不对），两者不要混。
```

---

## 9. 本文与其它文档的关系

| 想知道 | 读 |
|---|---|
| 要什么能力（需求编号、判据） | [`../REQUIREMENTS.md`](../REQUIREMENTS.md) |
| M4 交付到哪一步 | [`../PLAN.md`](../PLAN.md)、[`../DEV-KPI.md`](../DEV-KPI.md) |
| 每轮发生了什么（缺陷出处） | [`../ROUND-LOG.md`](../ROUND-LOG.md) |
| 为什么是这个设计（决策与被推翻的方案） | [`../decisions.md`](../decisions.md)（尤其 D73–D78） |
| 怎么部署（锚点/成员/Docker/systemd） | [`../../deploy/MESH-NET.md`](../../deploy/MESH-NET.md) |
| systemd 单元的前置 | [`../../packaging/systemd/README.md`](../../packaging/systemd/README.md) |
| 凭证的信任模型（为什么要两段入网） | [`CREDENTIAL.md`](CREDENTIAL.md) |
| 验收判据的纪律来源 | [`../CONVENTIONS.md`](../CONVENTIONS.md) §2（测试纪律） |
| 多宿主设计（未来形态，不在 M4 验收范围） | [`MULTI-HOMING.md`](MULTI-HOMING.md) |

---

## 10. 结果台账

> 每格一行，共 52 行。`go run ./tools/acceptance check` 校验这一节，`go test ./...` 里的守卫跑同一套规则。
> 留空或写「未验」都算未验收。状态四种：`✔` 判据达成且有证据；`◐` 只达成一部分；`✘` 真跑了、判据没达成；`未验` 没跑或跑不了。
> `✔` 必须带被测 SHA、复测人、日期，证据要能解析到仓库里的一个测试名或一个 `文件:行`。
> 其它三种后面跟破折号写清缺什么、需要谁。标记之间的行只通过 `go run ./tools/acceptance apply <tsv>` 合入，不手改。
>
> **★ 「被测 SHA」必须是真正携带那个证据的那一笔。** 证据指向的测试文件若还没提交，
> 工具会拒绝这一行（裸测试名也一样：它所在的文件必须是仓库携带的）——
> **⇒ 工作顺序是：写守卫 → 提交守卫 → 合台账 → 跑门禁。**
> **`复测人 = CI`** 的意思是「那条测试会在 CI 里跑」，所以它只能落在**已经推上去、
> 且 CI 在其上绿过**的提交上 —— 在本地绿不算数。


<!-- ledger:begin -->
| 格 | 状态 | 被测 SHA | 证据 | 复测人 | 日期 |
|---|---|---|---|---|---|
| A1 | ✔ | 1f7c12e | internal/cli/mesh_test.go:TestCLIInitCreatesIdentity; mutation:internal/cli/mesh_test.go:53（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 删掉 runInit 里那行「device identity created」的打印 ⇒ 身份文件照样写、退出码照样 0、★ 而操作员什么也没看见、★ 这条红） | CI | 2026-10-23 |
| A2 | ✔ | 1f7c12e | internal/cli/mesh_test.go:TestCLIAccountWorkflow; mutation:internal/cli/mesh_test.go:117（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 跳过 runAccountCreate 里的 acc.Save ⇒ 账号生成却从不落盘、★ 下一步 device-add 报「account.json not found」、★ 这条红） | CI | 2026-10-23 |
| A3 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestAccountShowPrintsBothPublicKeyForms; mutation:internal/cli/acceptance_more_test.go:422（★ 记录就是这条守卫自己的文档注释：★ 删掉 mesh.go 里的 pubkey.hex 打印 ⇒ 旧守卫绿、这条红） | CI | 2026-11-27 |
| A4 | ✔ | 1f7c12e | internal/cli/mesh_test.go:TestCLIAccountWorkflow; mutation:internal/cli/mesh_test.go:117（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 device-add 写的证书名从 <deviceID>.cert.json 改成 <deviceID>.certificate.json ⇒ 退出码照样 0、★ 而判据要的那个文件不存在、★ 这条红。★ ★ 而 A2 与 A4 共用这条守卫，★ ★ 所以注释里写明了各对应哪一条变异） | CI | 2026-10-23 |
| A5 | ✔ | ff5119d | internal/cli/discovery_test.go:TestMeshBootstrapApprovalFlow; mutation:docs/DEV-KPI.md:342（★ Round 135 补指针：★ 记录已存在（★ 删掉那条审批分支 ⇒ 守卫红），★ 只差指针） | CI | 2026-11-03 |
| A6 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestInviteJoinPrintsThePubkeyAndTheApproval; mutation:internal/cli/acceptance_more_test.go:505（★ 记录就是这条守卫自己的文档注释：★ 删掉 discovery.go 里的 PUBKEY: 或 approved: 打印 ⇒ 旧守卫绿、这条红） | CI | 2026-11-27 |
| A7 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestCredentialJoinSaysItEnrolledWithTheTeamCredential; mutation:internal/cli/acceptance_more_test.go:601（★ 记录就是这条守卫自己的文档注释：★ 删掉 discovery.go 里的 Enrolled with a team credential 打印 ⇒ 旧守卫绿、这条红） | CI | 2026-11-27 |
| A8 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestCredentialQuotaRefusesTheThirdDeviceWithTheNamedReason; mutation:internal/cli/acceptance_more_test.go:668（★ 记录就是这条守卫自己的文档注释：★ 把 enroll.go 的拒绝理由改掉、原文消失 ⇒ 旧守卫绿、这条红） | CI | 2026-11-27 |
| A9 | ✔ | 5931111f483ae0fdef9d125e39f3a1f7fcd03ecf | internal/cli/cred_expiry_e2e_test.go:TestExpiredCredentialIsRefusedEndToEnd; mutation:internal/cli/cred_expiry_e2e_test.go:308（★ 记录就是这条守卫自己的变异记录：★ 把 internal/identity/delegation.go:125 的 `if now.After(d.ExpiresAt)` 中性化 ⇒ 锚点对已过期凭证回了 HTTP 200 / ok:true，设备进了网络，这条红；★ ★ 而把 internal/cli/join_cred.go:127 单独中性化 ⇒ 这条仍绿（客户端在 discovery.go:847 的 cred.Verify 就拒了），★ ★ 两处一起中性化才红、★ ★ 且红在 phase 1） | 值守（本地） | 2026-11-30 |
| A10 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestCredentialJoinSaysItRenewedItsCertificate; mutation:internal/cli/acceptance_more_test.go:756（★ 记录就是这条守卫自己的文档注释：★ 删掉 discovery.go 里的 certificate renewed 打印 ⇒ 旧守卫绿、这条红） | CI | 2026-11-27 |
| A11 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestSigtermToAJoinProcessMakesTheAnchorViewSayOffline; mutation:internal/cli/acceptance_more_test.go:946（★ 记录就是这条守卫自己的文档注释：★ 让 join 循环的 ctx.Done 分支不再调 gracefulLeave() ⇒ 这条红） | CI | 2026-11-27 |
| B1 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestStatusOnALiveSessionListsMembersOnlineEndpointsAndLastSeen; mutation:internal/cli/acceptance_more_test.go:1170（★ 记录就是这条守卫自己的文档注释：★ 去掉 status.go 每行里的 endpoints= 与 last_seen= ⇒ 旧守卫绿、这条红） | CI | 2026-11-27 |
| B2 | ✔ | 5931111f483ae0fdef9d125e39f3a1f7fcd03ecf | internal/cli/acceptance_more_test.go:TestStatusProbeOnALivePeerReportsDirectReachability; internal/cli/status_noprobe_guard_test.go:TestStatusWithoutProbeReportsUnknownForEveryMember; mutation:internal/cli/status_noprobe_guard_test.go:74（★ 变异：★ 把 CLI 在没有 probe 时写的 reachability 从 statusReachability(mv) 改成 reachabilityDirect ⇒ ★ ★ **伪造**了一个可达性结论 ⇒ 这条红，★ ★ 而旧的那条纯函数守卫保持 GREEN ⇒ ★ ★ ★ 它证明的是「这个函数返回 unknown」，★ ★ ★ 不是「CLI 不伪造」。★ ★ ★★ ★ ★ 而判据的「direct 或 relay」那一支**在 CLI 上不可达**，★ ★ ★★ ★ ★ ★ ★★ ★ ★ Round 136 实测：★ ★ ★★ ★ 造了第二个纯出站成员，★ ★ ★★ ★ 它的行仍报 `reachability=direct`，★ ★ ★★ ★ ★ 因为它公告了锚点的端点。★ ★ ★★ ★ ★ 机制与那条产品侧的缺口见 `docs/ROUND-LOG.md` 的 Round 136 一节） | 值守（本地） | 2026-11-30 |
| B3 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestDirectMeshPingReportsLossPercentileAndLink; mutation:internal/cli/acceptance_more_test.go:1306（★ 记录就是这条守卫自己的文档注释：★ 把 linkClass 写死 ⇒ 旧守卫绿、这条红） | CI | 2026-11-27 |
| B4 | ✔ | bb1e225 | internal/cli/m4acceptance_runtime_test.go:TestTheRelayedPingNamesTheRealAnchor,TestTheRelayedPingRunsTheCommandAndPrintsTheLine; mutation:internal/cli/m4acceptance_runtime_test.go:287（★ 记录就是这条守卫自己的文档注释：★ 把 linkClass = "relay via="+… 改成 "relay" ⇒ 旧守卫绿、这条红） | CI | 2026-11-25 |
| B5 | ✔ | bb1e225 | internal/cli/acceptance_runtime_test.go:TestMsgReportsADeliveryThatActuallyArrived; internal/cli/m4acceptance_runtime_test.go:TestMsgAndRunGoThroughTheRelay; mutation:internal/cli/m4acceptance_runtime_test.go:596（★ 记录就是这条守卫自己的文档注释：★ 去掉 runMsg/runRun 的 DialConfig 里的 Picker ⇒ 纯出站目标不可达、这条红） | CI | 2026-11-25 |
| B6 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestChainSendToReceiverPrintsItsArrivalAndTheDigestMatches; mutation:docs/ROUND-LOG.md:5347（★ Round 135 补指针：★ 记录已存在（★ 删掉 join 的接收打印 ⇒ 「📬 行 30 秒未出现」红）） | CI | 2026-11-28 |
| B7 | ✔ | d9e31e7 | internal/cli/acceptance_runtime_test.go:TestRunInfoPrintsTheAcceptanceLines; internal/mesh/exec_info_version_test.go:TestInfoVerbReportsTheCmeshVersion; mutation:internal/mesh/exec_info_version_test.go:50（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 @info 里的 version 与 go 两个字段对调 ⇒ 「version」又报 Go 工具链、★ 这条红） | CI | 2026-11-24 |
| B8 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestRunCatMovesEveryAcceptanceSizeByteExact; mutation:docs/ROUND-LOG.md:5389（★ Round 135 补指针：★ 记录已存在（★ 删掉夹具的重拨 ⇒ 60.03 s 红）） | CI | 2026-11-27 |
| B9 | ✔ | c10dfee | internal/cli/benchacceptance_test.go:TestTheBenchReportsBothDirectionsAndMatchingCounts（★ Round 132 剔除了一条指针：`TestTheBenchDoesNotStall` 断言的是**墙钟** —— 「64 KB 要在 10 秒内跑完」—— **★ 那是本机的性能事实，不是产品性质**，判据要的是 `sent==received`，**而且它在慢 CI 上会假红**。★ 承重的断言在留下的这一条里：`direction=both` · `sent==received` · `sent==请求的大小`；**多档尺寸由 B10 承接**）; mutation:internal/cli/benchacceptance_test.go:60（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 runBenchStream 返回的 ReceivedBytes 写成 0 ⇒ 计数说「received=0」而字节其实全到了、★ 这条红） | CI | 2026-11-30 |
| B10 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestBenchMovesEveryAcceptanceSizeIntact; TestBenchMovesTheAlignedSizesIntact; mutation:internal/mesh/acceptance_more_test.go:230（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 bench 收帧的长度判断从 > 改成 >= ⇒ 满帧被拒、★ 1 MiB/8 MiB/32 MiB 三档红。★ ★ 而这一条我亲手验过：★ 改坏 ⇒ 红（★ 报「the bench at 1048576 bytes failed: mesh: invalid bench data length」）、★ 还原 ⇒ 绿） | CI | 2026-11-27 |
| C1 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestChainCredRevokeTearsDownAnEstablishedDirectSessionThroughTheAnchor; mutation:docs/ROUND-LOG.md:5350（★ Round 135 补指针：★ 记录已存在（★ 跳过 SaveMembersMerged ⇒ 14.7 s 红）） | CI | 2026-11-28 |
| C2 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestARevokedMemberLosesItsRelayFlowWithAnAbortNotAFin; mutation:internal/mesh/acceptance_more_test.go:455（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 tearDownFlow 强制分支里的 abortSessionWithCode 换成 flow.req.Close() ⇒ 请求方看到的是干净的 EOF 而不是 ABORT、★ 这条红） | CI | 2026-11-27 |
| C3 | ✔ | 97f19b1f601ea4e92fff9054964855e2672a2849 | internal/cli/m4acceptance_runtime_test.go:TestARevokedDeviceIsToldItWasRemoved（★ 三条路各有各的守卫与各自的变异记录。★ ★ 判据这一版是三段式（① 新握手失败（不要求错误文本）· ② 常驻 join 报 membership lost 并点名 member list · ③ 一次性命令报 removed from this network 且不得报成不可达）★★ ★★ 而旧判据点名的措辞（已被移出网络）**没有一条产品路径会打印**，★★ ★★ ★ 那正是这一格降为 ◐ 的原因。★★ ★★ ★ 而 ③ 那条路**曾经是死代码**（★ 用已过期的 waitCtx 去 announce，★ ★ 请求出不了进程，★ ★ 401 到不了，★ ★ 于是「removed from this network」永远不产生）—— ★ ★ 修好在 b80a3f5，★★ ★★ ★ 而它自己的文件头与另一处注释**在修好之后还写着「这条路是死的」**，★★ ★★ ★ 留了一个月，★★ ★★ ★ 本轮改正（★ 并把变异记录写进那三条守卫自己的注释里）。★★ ★★ ★ 而 ① 那条路**不查错误文本是判据要的**，★★ ★★ ★ 不是漏掉——★★ ★★ ★ 措辞由 ② 与 ③ 各钉一句，★★ ★★ ★ 再加第三句就会变成「判据要求一句产品从不打印的话」。★★ ★★ ★ ★ ★ 三条变异都自己跑过（★ 改坏 ⇒ 红 ⇒ 还原 ⇒ 绿）★★ ★★）; internal/cli/revocation_one_shot_test.go:TestTheOneShotCommandSaysTheDeviceWasRevoked; internal/mesh/direct_test.go:TestRevokedMemberCannotConnect; mutation:internal/cli/m4acceptance_runtime_test.go:761（★ ② 的变异记录：★ 删掉 discovery.go 里那行 membership lost 的打印 ⇒ 常驻那条路什么也不说 ⇒ 守卫红）; mutation:internal/cli/revocation_one_shot_test.go:123（★ ③ 的变异记录：★ 把 meshcmd.go 的 announceCtx 改回 waitCtx ⇒ 那个已经过期的上下文 ⇒ 401 到不了 ⇒ 一次性那条路退回死代码 ⇒ 守卫红）; mutation:internal/mesh/direct_test.go:467（★ ① 的变异记录：★ 去掉监听侧的成员校验 ⇒ 被撤销的设备能连上 ⇒ 守卫红） | CI | 2026-12-01 |
| C4 | ✔ | bb1e225 | internal/cli/m4acceptance_runtime_test.go:TestTheRotationReportsWhatItDidAndTheListShowsIt; internal/cli/cred_revoke_test.go:TestCredRevokeRemovesTheMembersFromTheRoster; mutation:internal/cli/m4acceptance_runtime_test.go:828（★ 记录就是这条守卫自己的文档注释：★ 去掉 cred.go 里的两行报告打印 ⇒ 名册照变、报告没了、这条红） | CI | 2026-11-25 |
| C5 | ✔ | bb1e225 | internal/cli/m4acceptance_runtime_test.go:TestTheRotationReportsWhatItDidAndTheListShowsIt; internal/cli/cred_fresh_test.go:TestCredListShowsTheRevokedCredentials; mutation:internal/cli/m4acceptance_runtime_test.go:828（★ 记录就是这条守卫自己的文档注释：★ 去掉 cred.go 里的两行报告打印 ⇒ 名册照变、报告没了、这条红） | CI | 2026-11-25 |
| C6 | ✔ | f428483 | internal/cli/cred_fresh_test.go:TestCredRevokeWorksOnAnAnchorWithNoMembersYet; mutation:internal/cli/cred_fresh_test.go:43（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 runCredRevoke 里的 LoadMembersOrEmpty 换成 LoadMembers ⇒ 还没有 members.json 的新锚点上撤销失败、★ 这条红） | CI | 2026-11-21 |
| C7 | ✔ | ed33395 | internal/cli/cred_prerevoke_test.go:TestEnrollRefusesAPreRevokedCredential,TestCredRevokeOfAnEnrolledCredentialBlocksRejoin,TestARevokedCredentialCannotResurrect; internal/cli/cred_status_test.go:TestTheJoinerAsksTheAnchorWhyItCannotEnrol; mutation:internal/cli/cred_prerevoke_test.go:154（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 删掉 enrollDevice 里那段 CredentialRevoked 的拒绝分支 ⇒ 预撤销的凭证也能入网、★ 这条红） | CI | 2026-11-22 |
| C8 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | internal/cli/acceptance_chain_test.go:TestChainTheRateQuotaFlagThrottlesTheAnchorsTrunk; internal/cli/m4acceptance_runtime_test.go:TestTheRelayQuotaFlagsConstrainTheAnchorsTrunk（★ Round 132 补齐指针：判据点两个旗标 —— `--relay-max-streams` 与 `--relay-max-bytes-per-sec` —— 而这一格原来只列了速率那一半。★ **流数那一半的守卫一直存在** —— 真锚点进程带 `--relay-max-streams 1`，第二条中转被拒 —— **同样是指针漏了**。★ 现补齐两个旗标各一条）; mutation:docs/ROUND-LOG.md:5351（★ Round 135 补指针：★ 记录已存在（★ 限额 ×0 ⇒ 44.2 s 红）） | CI | 2026-11-30 |
| D1 | ✔ | 787964d | internal/relay/cockpit_test.go:TestPanelRedirectsToItsSlashForm,TestCockpitAssetsLoadThroughTheMount,TestCockpitIsServedAtPanel; mutation:internal/relay/cockpit_test.go:288（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 /panel/ 的路由从 handleCockpit 换成 handlePanelLite ⇒ 这条红） | CI | 2026-11-14 |
| D2 | ✔ | dc7916fd690248ec205bec45992b95d490dcc602 | internal/relay/panel_test.go:TestPanelDataRequiresToken; internal/relay/panel_test.go:TestPanelRejectsTokenInQueryString; internal/relay/panel_test.go:TestPanelPayloadMatchesRoster（★ 三态全测，而且是真端到端 —— 起真的 HTTP 服务器、走真的 http.Get：无令牌 → 401 且 **401 的 body 不泄露名册数据** · `?token=` 查询串 → 401，只认 header · `X-Panel-Token:` header → 200。★ Round 129 那一轮降级，是因为**被测 SHA 那一列记的是 `b2cea76`，而那个 commit 不携带 `TestPanelPayloadMatchesRoster`** —— **判据没问题，记账那一格写错了**。⇒ 被测 SHA 改为携带全部三个测试的那个 commit，三条本地全过。★ 形态说明 —— 那三态是在**进程内**验的，起真的 HTTP 服务器、走真的 http.Get，**不是真机上的锚点**。判据要的是令牌三态本身，而这三条把三态都测到了；同组的 D1 也是这样升的，它的守卫同样在进程内。★ 若网主要求「必须在真机锚点上量一遍面板令牌三态」，那是**另一件事** —— **这一格不因此变成未验，但那一层要网主说清**）; mutation:internal/relay/panel_test.go:81（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 删掉 handleAPIMesh 里的 panelAuthorized 闸门 ⇒ 这条红） | CI | 2026-11-29 |
| D3 | ✔ | 236e50925f1030239e3f5db45c699d1a946714fb | internal/relay/cockpit_test.go:TestCockpitHasNoDemoControls; internal/relay/cockpit_test.go:TestCockpitShippedBinaryCarriesNoDemoContent; internal/relay/cockpit_test.go:TestCockpitSpecPlaceholderStaysOnTheSpecPage; internal/relay/cockpit_test.go:TestCockpitLivePathNamesNoUnknownIdentity（★ Round 132 升格：**字面「命中 0 个」现在成立了** —— 实测新产物里旧的 8 个示意名全部 **0 命中** —— 而旧 bundle 上这 8 个名字实测共 8 处。新产物把它们换成了 `spec-example-*` 族，8 个名字各带区域与次数上限。★ **而「示意占位」这个语义没有被删掉** —— 示意名从「豁免名单」换成了「示意名名单」，**结构照旧**：每个名字带 scope，只能在规范页区域，且次数有上限；`cockpitCheckPlaceholderScope` 照旧钉住「出现在区域之外」与「次数超限」；免责句守卫 `TestCockpitDesignSpecCarriesItsDisclaimer` 照旧在。★ 所以这一格不是「把守卫拆了换绿」，是「换了名字，约束还在」。★ 而且守卫比原来更严：新增一条按 `spec-example-` 前缀扫描产物 —— **一个没登记的示意名会被抓住**，不只登记在册的那些受约束。★ 变异验证：往产物里塞一个 `spec-example-ghost` ⇒ `TestCockpitLivePathNamesNoUnknownIdentity` 立刻红，变异体已撤回；★ 值守独立复核过 —— 自己跑同一条变异 + 逐字节复原产物，md5 一致。★ ★ **被测 SHA 那一列填的是 `236e509` 而不是 `bf0472b`** —— 那几条守卫是 Round 132 才写的，★ 而 `bf0472b` 的 `cockpit_test.go` 里没有 `TestCockpitSpecPlaceholderStaysOnTheSpecPage`；★ 这一格验的是「改名后的产物」，而改名与重建在 `236e509` 之后 ⇒ ★ 这一列指的是「守卫与产物都在的那一笔」，★ 而它要等本轮提交之后才有准确的 SHA）; mutation:docs/ROUND-LOG.md:8083（★ Round 135 补指针：★ 记录已存在（★ 往产物里塞 spec-example-ghost ⇒ 守卫立刻红）） | CI | 2026-11-30 |
| D4 | ◐ — 缺：**外部那一环**（★ 仓库侧这一轮补齐了）。★ 判据原文「**图例**与节点列表逐一对齐 payload」按字面读是「图例由 payload 生成」，★ 而产品里图例是**四行字面量常量**（`IsometricMeshCockpit.tsx:2406-2430`）—— ★ **它不需要是**（图例是符号表，解释符号，不复述数据）⇒ **按字面判据无法用仓库内测试钉住**（★ 断言一个常量「被驱动」就是断言一个常量）。★ **Round 133 补齐了仓库侧**：新增 `internal/relay/cockpit_render_test.go` 五条 bundle 级守卫 —— **D4**：`TestCockpitRosterGlyphsAreDecidedByThePayload`（每个符号都由 payload 字段判定 · 图例字形集合 == 名册可达状态集合（不多不少）· 每条图例文案所述状态 == 该字形在渲染分支中的判定条件）· `TestCockpitRosterGlyphGuardRejectsAFakedRoster`（**4 个变异**）· `TestCockpitPayloadNeverSaysRelayWithEndpoints`（Go 侧可达性契约）；**★ 值守独立复核过那 4 个变异的红字原文**（★ 且守卫读**嵌入产物**，★ HEAD 与工作区两份产物均零违规）。★ **判据建议改写**（待网主裁定）：「名册节点的状态由 payload 字段判定（`online` / `is_anchor` / `endpoints.length` / `transport`），且**图例与节点列表一一对应** —— 图例字形集合 == 名册可达状态集合（不多不少），每条图例文案所述状态 == 该字形在渲染分支中的判定条件」—— ★ **★ 而这一格升 ✔ 还差「真实浏览器 + ≥2 成员形态」那一环的外部产物指针** | 236e50925f1030239e3f5db45c699d1a946714fb | internal/relay/cockpit_test.go:TestCockpitSceneDrawsOneNodePerRosterMember; internal/relay/cockpit_test.go:TestCockpitSceneCountGuardRejectsAFakedRoster; internal/relay/cockpit_test.go:TestCockpitSceneDeviceCountMatchesTheRosterMembers | 外部测试员（渲染层）+ CI | 2026-11-30 |
| D5 | ✔ | 042013e | internal/relay/panel_test.go:TestPanelShowsLastSeenForOfflineMember; internal/cli/status_test.go:TestStatusReportJSONIsStableAndKeepsOfflineMembers; mutation:internal/cli/status_test.go:31（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 statusMember.Online 的 tag 改成 online,omitempty ⇒ 这条红。★ ★ 而这条我亲手验过：★ 改坏 ⇒ 红（报「status JSON has no \"online\":false」）、★ 还原 ⇒ 绿） | CI | 2026-11-14 |
| D6 | ◐ — 缺：**判据那半句写错了 + 一个产品缺口**（★ 仓库侧这一轮补齐了）。★ 判据原文「**全页扫描速率单位零命中**」**不可能成立** —— 已提交 bundle 里 `MB/s` 实测 4 处（**2 处在聚合卡的 `!=null` 分支内**、2 处在成员行的 `==null` 三元里）。★ **Round 133 补齐了仓库侧**：新增 `internal/relay/cockpit_render_test.go` 的 `TestCockpitAggregateRateIsUncollectedWhenAMemberIsMissing`（聚合值的形状必须是「覆盖不全 ⇒ `null`」+ **速率单位只出现在 `X!=null&&…` 分支内**）与 `TestCockpitAggregateRateGuardRejectsAFakedAggregate`（**4 个变异**），★ **★ 值守独立复核过那 4 个变异的红字原文**（★ 且守卫不裸扫 `MB/s`，★ 它认的是「`MB/s` 前 300 字节内有 `X!=null&&`」的那个出现，★ 并反查该 `X` 必须是受保护的聚合 —— ★ **★ 所以「只坏了一个速率」不会漏网**）。★ ★ ★ **而这一轮还查出一条产品缺口（值守独立算过）**：聚合表达式是 `L.length===k.length ? L.reduce(…,0) : null`，★ 而 `L`（有遥测的成员）**恒为空**（`MinimalistProbeDashboard.tsx:107` 的 `useState({})`，★ 从不写入）⇒ **有一个在线成员时 `0≠1` ⇒ `null` ⇒ `未采集` ✓；★ 而没有在线成员时 `0===0` ⇒ 聚合 = `0` ⇒ 卡片渲染 `0.0 MB/s` ✗** —— **★ 这正是判据禁止的「把缺失当零」。★ 修法是一行**（`:147` 与 `:150` 加 `onlineMembers.length > 0 &&`）★ **而这是产品改动 ⇒ 本轮不动 ⇒ 等网主放行**。★ **判据建议改写**（待网主裁定）：「速率单位只出现在 `X!=null&&…` 分支内（缺失时单位与数字一并不出现；★ `MB/s` 在 bundle 里合法存在，★ **判据不要求零命中**）」—— **★ 而这一格升 ✔ 还差那个假零修掉（或在判据里显式限定）** | 236e50925f1030239e3f5db45c699d1a946714fb | internal/relay/cockpit_notcollected_test.go:TestThePayloadSaysNotCollectedInsteadOfAFakeZero | 外部测试员（渲染层）+ CI | 2026-11-30 |
| E1 | ✔ | bb1e225 | internal/cli/m4acceptance_runtime_test.go:TestTheStartupBannerSaysWhetherTheTrunkIsOn; mutation:internal/cli/m4acceptance_runtime_test.go:452（★ 记录就是这条守卫自己的文档注释：★ 删掉 OFF 横幅的打印 ⇒ 源码守卫绿、这条红） | CI | 2026-11-25 |
| E2 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestChainJoinCarriesTheTrunkFlagsAndJoinsTheTrunk; mutation:docs/ROUND-LOG.md:5348（★ Round 135 补指针：★ 记录已存在（★ 删掉 go joinRelayTrunk(...) ⇒ 92 s 红）） | CI | 2026-11-28 |
| E3 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | internal/cli/m4acceptance_runtime_test.go:TestTheRelayedPingRunsTheCommandAndPrintsTheLine; internal/cli/m4acceptance_runtime_test.go:TestMsgAndRunGoThroughTheRelay; internal/cli/acceptance_chain_test.go:TestChainSendToDeliversThroughTheRelayToAPureOutboundPeer（★ Round 132 补齐指针：判据要「四个动词全部走中转」，而这一格原来只列了 `send-to` 一条。★ **另外三个动词的守卫一直存在，只是记在 B4/B5 名下，本格自己一条都没有** ⇒ ★ 那不是「证据缺失」，是「记账把证据分散寄存了」⇒ **本格无法独立复核四分之三**。★ 现补齐：`mesh ping` 断言 `link=relay via=<锚点deviceID>` · `msg` 发送端报投递且接收端那行带原文 · `run @info` 中转过来的 stdout 带五行 · `send-to` 摘要逐字节相等 —— **四个动词各自有守卫**）; mutation:docs/ROUND-LOG.md:5349（★ Round 135 补指针：★ 记录已存在（★ 删掉 runSendTo 的 Picker ⇒ 99 s 红）） | CI | 2026-11-30 |
| E4 | ◐ — 缺：**判据与它想证的东西不对齐**（★ Round 132 把缺口从「方法缺失」换成了这一条）。★ **本地已有一个真实抓包守卫**（`internal/mesh/e2e_wire_capture_test.go` + `e2e_wire_pcap_test.go`，linux build tag，真 tcpdump + 真 pcap + 真 TCP 重组），三个臂同一抓包点同一捕获文件：**臂 A** 出厂 QUIC/TLS 路径 → 标记 **0 次**（56 个 UDP 包）· **臂 B** 明文 TCP 载体（**同一套 relay 协议/帧/握手**）+ 真封印 → 标记 **0 次**（24 个 TCP 包）· **臂 C** 同载体 + 封印中性化 → 标记**必须出现**（实测命中）⇒ **正向对照成立**，且有**非空洞性检查**（断言捕获里确有期望的端口流量）。★ **独立复核**（值守自己重新打包重跑，并用 tcpdump 自己的 ASCII dump 复核 pcap）：**只有臂 C 的标记在线上**，臂 A 与臂 B 都不在。★ **变异实验**：把 `Seal`/`Open` 的加密摘掉 ⇒ **臂 B 立刻抓到明文、守卫红、退出码 1** ⇒ **守卫是承重的**。★ ★ **而这恰恰证明了「这条判据不承重」**：**变异之后臂 A 依然 0 次** —— **封印在 TLS 之上（`relaytrunk.go:669` 的 `Seal` → `direct.go:490` 的 `deviceTLS()` → `:672` 的 `quic.Listen`）⇒ 出厂路径上没有「只关 E2E」这个状态 ⇒ **即便在授权主机上做原样的 tcpdump，那一格证明的仍然是 TLS，不是 E2E**。★ **建议判据改写成三段式**（要网主裁定）：① 端到端层 = 干道两腿只有 E2E 密文（进程内干道腿捕获 + 一条明文载体变体把归因从 TLS 摘干净）· ② 传输层 = 授权主机的 tcpdump（**这一格归 TLS，与 E4 的 E2E 主张分开记账**）· ③ 正向对照 = 明文载体上摘掉封印后抓包必须命中。★ **本地容器内已跑通 ①②③ 的缩小版并留下 pcap 产物与命令原文**；**授权主机上的 tcpdump 那一格仍未验**。★ **诚实边界**：容器内 loopback 的抓包 **≠ 真实网卡上的抓包**（无物理网卡、无驱动、无 MTU/分片/offload、无跨主机路径）⇒ **不能替代授权主机上的那次实验**。★ **注意**：证据列指向的是**仓库里已有的那两个守卫**（`614288d` 携带它们），★ 而新写的抓包守卫在本轮还没有被任何 commit 携带 —— ★ 台账工具的「被测 SHA 必须携带证据」这条新规则**当场抓住了这一点**（这正是它该做的事）⇒ **⇒ 它进台账要等它自己被 commit 之后**（而 commit 要等网主放行） | 614288d | internal/mesh/e2e_test.go:TestE2ECiphertextHidesThePlaintext; internal/mesh/relaytrunk_test.go:TestRelaySessionTheTrunkCannotReadThePayload | 值守（本地容器）+ CI | 2026-11-30 |
| E5 | ✔ | 5b3e571249deb6c7aaca53ccbc8c53afd4833f55 | internal/mesh/acceptance_more_test.go:TestTheRelayCarriesThreeMebibytesByteForByte; internal/mesh/relaytrunk_bigfile_test.go:TestTheRelayCarriesAFileOfEverySize（★ 两个半边都有了。mesh 层 = 真监听器 + 真文件处理器，3 MiB 与 44 B→3 MiB 六档，双端摘要逐字节相等。CLI 层 = 外部测试员的三进程回环形态：锚点带 --relay-trunk + 一个没有自己 endpoint 的纯出站成员，所以拓扑上只能走干道。send-to 3 MiB 两轮退出码均 0、输出 receiver verified、双端 sha256 逐字节相等 + cmp BYTE_IDENTICAL，控制 ping 报 link=relay via=锚点deviceID。吞吐只报下界 8.7–10.8 MiB/s，全程含握手，未做纯传输段计时。★ 诚实降级：那台机器无 root，UDP rmem 208 KiB — quic-go 想要 7168 KiB，3 MiB 量级不受影响，更大量级可能以 TIMEOUT 翻车。★ 关于拓扑：§4.3 说回环验不了的是 NAT 方向性、hairpin、大文件公网吞吐，而 E5 的判据要的是正确性 — 传完 + 摘要相等 — 不是公网吞吐。那个「1 MiB 在真公网 hairpin 上 0/5」是另一个未定位因素，缓冲那一半已证因果，不在 E5 的判据里）; mutation:internal/mesh/relaytrunk_bigfile_test.go:271（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 删掉 relay 写侧的 limit 截断 ⇒ 1 MiB 以上的文件过不去、★ 而小消息照过、★ 这条红） | 外部代理（CLI 层）+ CI（mesh 层） | 2026-11-29 |
| E6 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | internal/mesh/acceptance_more_test.go:TestARevokedMemberLosesItsRelayFlowWithAnAbortNotAFin; internal/mesh/acceptance_more_test.go:TestTheRevokedRelayFlowTearsDownWithoutTellingTheRequesterWhy（★ Round 133 改指针：★ 原来只列了后面那一条，★ 而**那条测试的名字与它当前断言的内容相反** —— 名字说「WithoutTellingTheRequesterWhy」，★ 而 HEAD 的代码断言的是「请求方必须看到 revoked 的理由」—— `acceptance_more_test.go:672` 的 `it must say the relay was torn down because a member of the relay was revoked`⇒ **★ 任何人按名字去复核会得到相反的结论。★ 现补上真正钉住判据那半的那一条**—— `TestARevokedMemberLosesItsRelayFlowWithAnAbortNotAFin` 断言流被拆且在网线上是 **abort 即 QUIC stream error 而不是 FIN**—— **★ 判据要的「流被拆」与「请求方看到可操作的拒绝理由」两半，★ 现在各有一条指针**。★ 而这一格仍是 ◐ 候选：**它的变异证据 `ROUND-LOG:5358` 证明的是「理由到达请求方」这条产品修复，★ 而两半各自的守卫没有独立的变异证据**）; mutation:docs/ROUND-LOG.md:8549（★ Round 135 补指针：★ 记录已存在（★ 回退成码 0 ⇒ 守卫红）） | CI | 2026-11-30 |
| E7 | ✔ | 8e72672b399f6a6e2ecb060fac53a01748f8a4a5 | TestTheDirectPathIsStillChosenWhenTheRelayIsAvailable; mutation:internal/mesh/acceptance_more_test.go:780（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 direct 路径挪到候选的最后 ⇒ 走的是中转、★ 这条红。★ ★ 而中转仍然可用、★ 所以守卫自己的前提还成立） | CI | 2026-11-27 |
| F1 | ✔ | 236e50925f1030239e3f5db45c699d1a946714fb | packaging/install_closure_test.go:TestTheShellInstallerRefusesATamperedAsset; tools/cmesh-install/checksum_e2e_test.go:TestATamperedPayloadIsRefusedAndNothingIsInstalled; tools/cmesh-install/checksum_e2e_test.go:TestTheInstallerExitsNonZeroOnAChecksumMismatch; mutation:packaging/mutation_test.go:222（★ Round 133 补齐了它缺的变异证据：★ **那 16 条常驻变异里没有一条改的是摘要比对**—— 比对点在安装器与安装脚本的那两行 ⇒ **★ 而 F1 守的是最不可逆的操作**。★ 现补两条并进常驻装置：`checksum-comparison-go` —— 把 Go 侧的比对改成与自身比，⇒ 恒成立 ⇒ 拒绝分支成死代码；`checksum-comparison-shell` —— 把 shell 侧比较式的右边换成左边。—— **★ 定点性双向验过**：Go 侧变异只让 Go 侧两条守卫红、shell 侧变异只让 shell 侧那条红，★ 且反向隔离下对面的整个包仍绿。★ ★ 而**那 16 条常驻变异从 2026-11-25 落盘起一直是 opt-in，★ 从来没有在 CI 里跑过**—— `CMESH_MUTATION_CHECK` 在 CI 里零命中，★ 历史上从未有过 ⇒ **★ commit body 里「14 条变异全部被抓住」这句话从来没有被 CI 验证过，★ 它只在作者本机跑过。**★ 现已在 CI 里加一步带 `CMESH_MUTATION_CHECK=1` 跑它—— 16 条约 10 s wall，★ 边际成本约 15 s —— ★ 且这一步是承重的：★ 把那条守卫改成空壳后跑同一条 CI 命令 ⇒ 立刻红 —— 原文是 the mutation SURVIVED: … stayed GREEN after the fix was reverted。★ ★ 而这一格的正向半边 —— 未篡改的 release 退出 0 并落盘 —— 也有对照臂，★ 只是原来没列进证据列；★ 而 `TestTheInstallerExitsNonZeroOnAChecksumMismatch` 与 `TestATamperedPayloadIsRefusedAndNothingIsInstalled` 两条守卫由上面那条变异记录管着） | CI | 2026-11-30 |
| F2 | ✔ | 5931111f483ae0fdef9d125e39f3a1f7fcd03ecf | internal/cli/verify_rc_test.go:TestVerifyTamperedDigestExitsWithCodeOne;internal/cli/verify_rc_test.go:TestVerifyAcceptsTheSha256ArgumentForm;internal/cli/verify_rc_test.go:TestVerifyUsageErrorsExitWithCodeTwo;internal/cli/verify_rc_test.go:TestVerifyRefusesToRunAFileWhoseDigestDoesNotMatch;internal/cli/verify_test.go:TestVerifyRejectsMismatchedDigest;mutation:internal/cli/mutation_test.go:72（★ 变异：★ 把 `--sha256` 分支的退出码从 1 改成 2 ⇒ 只有新守卫红（★ `verify_rc_test.go:112` 报「a tampered file exited 2, want 1」），★ 而旧守卫 `TestVerifyRejectsMismatchedDigest` 保持 GREEN ⇒ ★ ★ rc=1 不是巧合）;mutation:internal/cli/mutation_test.go:164（★ 变异：★ 把用法错误的退出码从 2 改成 1 ⇒ 只有 `TestVerifyUsageErrorsExitWithCodeTwo` 红（★ 报「verify exited 1 for the wrong command line [verify], want 2」），★ 而旧守卫保持 GREEN⇒ ★ ★ 判据里「rc=1 而 rc=2 是用法错误」那两个码之间的界线被钉住了）;mutation:internal/cli/mutation_test.go:113（★ 变异：★ 把拒绝执行的那一段摘掉 ⇒ 摘要不符的文件被放行 ⇒ `TestVerifyRefusesToRunAFileWhoseDigestDoesNotMatch` 红，★ 而摘要相符的文件被拒 ⇒ `TestVerifyAcceptsTheSha256ArgumentForm` 一并红） | 值守（本地） | 2026-11-30 |
| F3 | ✔ | 92684c2 |  tools/cmesh-install/installclosure_test.go:TestTheInstalledVersionDirectoryIsTraversable; tools/cmesh-install/installperms_test.go:TestTheInstalledTreeIsTraversableUnderARestrictiveUmask; packaging/install_closure_test.go:TestTheInstallTreeIsTraversableByTheServiceUser,TestTheInstallRootIsNotOwnerOnly; mutation:packaging/mutation_test.go:273（★ **本轮补的变异证据**：★ `install-version-dir-perms-go` 与 `install-version-dir-perms-shell`（★ 把版本目录那一层的 `chmod 0755` 改成 `0700`）⇒ 守卫红。★ ★ **而这一轮查出一件事**：★ 之前那两条常驻变异**只覆盖到「安装根 / versions/ 这一层」**，★ **而判据那句「`versions/<v>/` 是 0755」此前从没有任何变异证据** —— ★ **守卫生效，但从未被证明能红**）  | CI | 2026-11-25 |
| F4 | ✔ | c0714cae8f8e17a67f7aa450a81bfb70e99c595b |  deploy/anchor/systemd_lifecycle_test.go:TestTheShippedUnitStartsUnderRealSystemdAndIsEnabled; mutation:packaging/mutation_test.go:312（★ 结果落在被测 SHA 上，不再是「方法」。容器里以真 systemd 作 PID 1 —— almalinux:9 带 systemd 252，两架构都有原生版本。跑的是**仓库里那份 unit**，断言读的是 systemd 自己的字段：ActiveState=active、NRestarts=0、journal 有服务自身日志、unit 被 symlink 进 multi-user.target.wants。★ 场景不许自己写死答案 —— 有一条守卫断言 harness 里没有 echo active 或 echo inactive。★ 两个出货 unit 各跑一遍 —— packaging/systemd/cmesh-discovery.service 与 deploy/anchor/systemd/cmesh-serve-discovery.service 是不同文件。★ 偏离一处，是容器限制不是 unit 缺陷：容器里 systemd 送不进 LoadCredential 的文件 —— systemd 252 与 255 都实测过，约 20 种容器组合。故用容器专用 drop-in 换投递方式：BindReadOnlyPaths + 导出同一个 CREDENTIALS_DIRECTORY。**ExecStart 一字未改、令牌仍不进命令行与环境。**★ 另一个 unit 的同形场景在 TestTheAnchorUnitStartsUnderRealSystemdAndIsEnabled。★ **本轮补的变异证据**：★ `shipped-unit-does-not-start`（★ 把出货 unit 的 `ExecStart` 指向一个不存在的二进制）⇒ 守卫红。★ ★ **而变异前后各跑一次**：★ 先在**未变异的副本**上确认守卫是绿的，★ 再跑变异后的副本 —— ★ **所以那个红可归因于变异，★ 而不是环境本来就坏**） | CI | 2026-11-29 |
| F5 | ✔ | c0714cae8f8e17a67f7aa450a81bfb70e99c595b |  deploy/anchor/systemd_lifecycle_test.go:TestTheShippedUnitStopsGracefullyOnSigtermWithStatusZero; mutation:packaging/mutation_test.go:339（★ 真 systemd 下实测：ExecMainCode=1 ExecMainStatus=0 Result=success，停机 0.035 s，UDP 直连端口立刻可重绑，同端口立刻重启成功。★ 一个真实陷阱：SIGTERM 若落在**还没装上 signal handler** 的进程上，得到的是 ExecMainCode=2 与 ExecMainStatus=15 —— 被信号杀死，而不是 0；两者从外面看一样，只有 code 能区分。⇒ 场景用 journal cursor 等服务**自己打出 listening banner** 之后才发信号，并**同时断言 code=1 与 status=0**。★ 「端口立即可重绑」指的是 **UDP 直连端口** —— TCP 端口被节点自身 self-announce 的 TIME_WAIT 占着，那是内核行为不是产品承诺。★ 另一个 unit 的同形场景在 TestTheAnchorUnitStopsGracefullyOnSigtermAndComesBackAfterAKillNine。★ **本轮补的变异证据**：★ `shipped-unit-stops-with-143`（★ 让 SIGTERM 变成 `exit 143`，★ **并把 `Restart=on-failure` 换成 `Restart=no`**）⇒ 守卫红。★ ★ **而那一半不是随便加的（实测，不是推测）**：★ `Restart=on-failure` 时 unit 在 143 之后进入★ `activating (auto-restart)`，★ **systemd 保留的 ExecMainStatus 是 143，★ 但五秒后新进程起来，★ harness 读到的是新进程的 `ExecMainStatus=0`** ⇒ **★ 失败被自动重启掩盖了，★ 判据反而「通过」**） | CI | 2026-11-29 |
| F6 | ◐ — 缺：**判据的字面口径与出货 unit 自相矛盾**（**要网主裁定**）。判据写「kill -9 → ≤5 s 自动拉起」，而两个出货 unit 都写 `RestartSec=5s` —— systemd 要等满 5 s 才拉新进程，最早也是 5 s + 调度 ⇒ **字面「≤5s」出货 unit 满足不了**。★ 实测（真 systemd 252 · 8 轮）：**5.04–5.16 s**；对照实验（同一 unit 改 RestartSec 为 1s/2s/5s）得 **1.03 / 2.05 / 5.04 s** ⇒ **恢复时间 = RestartSec + 调度**。★ 机制本身已由 CI 自动断言并全绿（新 PID + NRestarts 递增）：旧 PID 162 → 新 PID 4325 · NRestarts 0→1 · 恢复 5.043 s。★ 断言钉在**机制**上而时间只作事实上报 —— **收紧那个预算是产品决定，不是这条回归能悄悄定的**。★ ⇒ 二选一：网主改口径（≤RestartSec+调度 / ≤6 s），或改 RestartSec（则 F6 维持 ◐ 直到重测）。★ **Round 132 补**：① 「60 s 窗口第 5 次崩溃 ⇒ 永久 failed」这条机制**出货 unit 的注释里本来就写着**（`packaging/systemd/cmesh-discovery.service:160-190` 整段），`packaging/unit_invariants_test.go` 有两条守卫（`TestTheStartLimitLivesInTheUnitSection` / `TestTheStartLimitWindowIsReachable`，实测两条都 PASS）⇒ **缺的不是机制，是判据口径与裸机数字**。② ★ **改 RestartSec 不会被那两条守卫挡住**（实测：临时改成 `1s` 后两条守卫仍 PASS —— 窗口 60 s 仍长于 `RestartSec*(Burst-1)=4 s`；守卫拦的是「窗口太短、崩溃预算永远用不完」）；**真正的代价是另一个**：重启更快 ⇒ 同样 60 s 窗口里能起更多次 ⇒ **崩溃预算消耗更快**。③ ⇒ **三条动作，后果都已查明**：**(a) 只改判据口径**（零产品改动）· **(b) 改 RestartSec**（字面 ≤5s 成立，代价是崩溃预算消耗更快）· **(c) 拆成两格**（把「崩溃预算耗尽后不永久躺平」单列 —— **这一条目前任何判据里都没有**）。裸机数字仍缺（已第 2 次催办外部代理，alpha id=62；**「没有裸机环境」这句话本身就是可接受的答复**） | c0714cae8f8e17a67f7aa450a81bfb70e99c595b | deploy/anchor/systemd_lifecycle_test.go:TestTheShippedUnitComesBackByItselfAfterAKillNine | CI | 2026-11-30 |
| F7 | ✔ | d1c911ab1234cc947e2c126bb9b979ed7920b8d3 | TestTheUninstallReportsTheStateItRetained; TestThePurgeNamesTheStateItRemoved; TestUninstallRetainsStateUnlessPurged; mutation:packaging/install_closure_test.go:375（★ Round 135 补齐：★ 记录就是这条守卫自己的注释。★ 变异：★ 把 purge 的报告行里的 $STATE_DIR 去掉 ⇒ 这条红（报「did not mention the state directory it removed」）。★ ★ 而这一条我亲手验过：★ 改坏 ⇒ 红、★ 还原 ⇒ 绿，★ 且同族的卸载那条守卫保持绿） | CI | 2026-11-27 |
| F8 | 未验 — 缺环境：reboot 恢复（重启后服务自动起来、成员仍在网、systemd 17/17）需要重启生产服务器 175.24.139.148，尚未获得网主授权；ROUND-LOG §7.3 E-1 与 DEV-KPI 都记「reboot 恢复未验」。需网主授权重启该机，或提供一台可重启的 disposable VM。 | | docs/design/M4-ACCEPTANCE.md:895; docs/DEV-KPI.md:319; docs/PLAN.md:86 | 未署名 | |
| F9 | ✔ | 5931111f483ae0fdef9d125e39f3a1f7fcd03ecf | tools/mkrelease/manifest_test.go:TestTheManifestDigestsMatchEveryArtefact; tools/mkrelease/manifest_test.go:TestTheManifestNamesExactlyTheArtefacts; tools/mkrelease/main_test.go:TestAssembleProducesCompleteRelease; mutation:tools/mkrelease/mutation_test.go:76（★ 变异：★ 把 writeSums 的摘要换成常量 ⇒ 只有 TestTheManifestDigestsMatchEveryArtefact 红，★ 而旧守卫保持 GREEN）; mutation:tools/mkrelease/mutation_test.go:96（★ 变异：★ 让清单写出不存在的名字 ⇒ 只有 TestTheManifestNamesExactlyTheArtefacts 红，★ 而旧守卫保持 GREEN）; docs/ROUND-LOG.md:6489（★ ③ 外部实测：★ gh release view v1.0.0-rc2 资产 20 个、★ SHA256SUMS 19 行、★ 逐行摘要 19/19 相符、★ 20 个资产 URL 全部 200） | CI + 外部代理 | 2026-11-30 |
| F10 | ◐ — 缺**结果**（不是缺方法）：判据要的是「真实公网 `mesh ping` 100/100、0 丢」，而仓库里**没有任何一条守卫能在不做真实公网测量的前提下替代它** —— 全仓无 WAN 自动守卫（无 netns/STUN 穿透进 mesh 数据面；`internal/mesh` 不 import `internal/p2p`，STUN/打洞只存在于 `internal/cli/node.go` 的 peer 通道），`link=direct` 只在回环拓扑上钉住（`internal/cli/acceptance_more_test.go` 的成员绑 `127.0.0.1:0`）。**★ Round 129（2026-11-28，真实云主机）已复测过**：锚点 `bf0472b` + Mac 直连成员 + 纯出站成员 ⇒ `mesh ping` 10/10、丢 0、p50 66.7ms、p95 75.5ms、**link=direct**（中转臂 10/10、link=relay）。**★ 那次测的不是 100 次**（判据写的是 100/100），**而那次测的被测 SHA `bf0472b` 与现在推到 origin/develop 的 `5b3e571` 的 `internal/mesh/` 与 `internal/cli/` 逐字节相同**（实测 diff 为空）⇒ 只差「补一次 100 次的采样」这一步。**★ Round 132 把这条证据从「源码一样」升级成「被测的产物一样」**：用两个干净 worktree 各自构建后逐字节比，**`bf0472b`（生产锚点跑着它）与当前 tip `236e509` 的二进制 0 字节不同**（sha256 同为 `4db864ac…`；带 VCS 戳时差 358 字节，全部是 `vcs.revision` 戳；加相同 `-ldflags -X …cli.Version=` 后 0 字节差）。**★ 而 100/100 那次采样其实已存在过**（2026-11-17，ROUND-LOG:1381：100/100 · 0 丢 · p50 60.224ms · p95 71.079ms · `link=direct`）—— **但它不能填本格**：那次锚点跑的是 `34ae546`，**它与今天 `bf0472b` 之间的数据面源码差得很远**（`internal/mesh/` 的 `direct.go`·`session.go`·`udpbuffer.go`·`relaytrunk.go` 与 `internal/cli/` 的 `discovery.go`·`meshcmd.go`·`node.go`·`peer.go` 全都变了，**二进制 11,621,602 字节不同**）⇒ **它测的是另一个产物**。**★ ⇒ 差的东西被精确到一句话**：在生产锚点（跑 `bf0472b`）与一台有公网的客户端之间跑一次 `cmesh mesh ping --count 100 --state <成员state> --device-passphrase <口令> <锚点deviceID>`，期望 `--- <id>: 100/100 pings, lost 0 (0.0%), p50 …, p95 …, link=direct`，rc=0。**★ 不需要开任何新端口**（入站 UDP 18090 一直开着），**也不需要授权抓包或重启** —— 本机（Mac）就有公网，**唯一缺的是「能入网的成员身份」**（`cred create` 需要 `account.json`，而它只在锚点上 ⇒ 凭证须由生产锚点签发）。**★ 三个必须说清的事实**：① **入站 UDP 18090 一直开着**（网主 2026-11-10 开过，实测 18090 收得到 UDP、4500/4502 收不到；4500/4502 只影响合成 A/B 的临时端口，**不是本格前置**）—— **台账原来把它写反了**；② 旧记录说「锚点跑 34ae546」已过期——生产锚点现在跑的是 `bf0472b`（ROUND-LOG 5811 行实测 `跑着 bf0472b`）；③ 旧记录说「安全组 4500/4502 未开」不是本格的卡点，**卡点是本轮判据要的 100 次采样没有跑**。**⇒ 要升 ✔ 只差一件事：在真实公网上以推送 SHA 跑满 100 次** —— 网主一句话即可：*「在 175.24.139.148 上用 origin/develop 的 SHA 起锚点（UDP 18090 已在放行），放一台有公网的客户端机入网，然后 `cmesh mesh ping --count 100 --state <成员state> --device-passphrase <口令> <锚点deviceID>`」*；期望输出 `--- <id>: 100/100 pings, lost 0 (0.0%), p50 …, p95 …, link=direct`，rc=0。**★ 在此之前本格不得升 ✔**（有验收方法 ≠ 有验收结果） | bf0472b0ec429d7d4d1503d43c973a45b554ee4f | docs/DEV-KPI.md:382; docs/ROUND-LOG.md:1381; docs/ROUND-LOG.md:5568; docs/PLAN.md:79; docs/PLAN.md:101 | 值守 | 2026-11-29 |
<!-- ledger:end -->

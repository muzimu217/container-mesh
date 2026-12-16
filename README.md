# container-mesh (cmesh)

**把容器、电脑和云服务器连成一张自己的网。**

训练任务跑在云端，结果要送回电脑。两台设备加入同一张网后，用设备 ID 就能传文件、发消息、测延迟。容器无需 root、TUN 或 `CAP_NET_ADMIN`。

- **自己管理成员。** 自托管锚点负责发现和名册。你决定哪些设备能加入。
- **能直连，就直连。** 直连不通时，可经已开启的中转传输。只能出站的容器接入中转后，也能接收文件。
- **按需使用。** cmesh 提供应用层通信和端口转发，不接管系统路由，也不会自动打通机器上的所有服务。

[产品介绍](docs/PRODUCT.md) · [安装](#1-安装) · [三步组网](#2-三步组网)

```
   容器 A ─┐                        ┌─ 容器 D
   容器 B ─┼─ 发现节点(锚点) ───────┼─ 容器 E
   容器 C ─┘   名册 + 存活 + 端点    └─ 容器 F
        └──────── 点对点 QUIC 直连 / 中继兜底 ────────┘
```

---

## 1. 安装

发布页提供各平台静态二进制与 SHA256SUMS 校验清单。安装三步（下载 → 校验 → 落盘）：

> **当前预发布版为 `v1.0.0-rc5`（2026-12-13）。** 请下载发布页中的二进制并校验。rc5 的 Git 标签与 M4 封口提交不是同一版本，不能用标签源码代替发布资产复测。
> 所以下面用**版本化地址**——`releases/latest/download/...` 只有在存在正式
> release 时才可用，现在指过去是 404。六个平台的资产都已上传；下文按你的
> 平台选对应文件名。

```bash
# ① 下载（按你的系统与架构选一个）
#    linux/amd64
curl -fsSLO https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc5/cmesh-v1.0.0-rc5-linux-amd64
#    linux/arm64
curl -fsSLO https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc5/cmesh-v1.0.0-rc5-linux-arm64
#    darwin/amd64
curl -fsSLO https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc5/cmesh-v1.0.0-rc5-darwin-amd64
#    darwin/arm64
curl -fsSLO https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc5/cmesh-v1.0.0-rc5-darwin-arm64
curl -fsSLO https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc5/SHA256SUMS

# ② 校验完整性——不匹配就不要装
sha256sum -c SHA256SUMS --ignore-missing      # macOS 用 shasum -a 256 -c SHA256SUMS --ignore-missing

# ③ 安装到 PATH 上的目录
install -m 0755 cmesh-v1.0.0-rc5-linux-amd64 ~/.local/bin/cmesh
```

> `--ignore-missing` 是必要的：你只下载了**一个**平台的二进制，而 `SHA256SUMS`
> 覆盖除自身外的全部产物，没有它这一条校验会报「No such file」中断。但它同时
> 意味着「清单里有、实际没有」不会被发现——请确认你**下载的那一行**在输出里
> 显示为 `OK`。

也可以自行构建（无 CGO、单静态二进制；`-trimpath` 让二进制里不嵌构建机的绝对路径，
发布脚本用的正是同一组参数）：

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o cmesh ./cmd/cm
```

发布件覆盖 linux/amd64、linux/arm64、darwin/amd64、darwin/arm64、windows/amd64、
windows/arm64；组装命令见 `tools/mkrelease`：

```bash
go run ./tools/mkrelease --in dist/bin --out dist/release --version v1.0.0
#   需要 packaging/install.sh 存在（发布必带安装器）；缺它会明确失败且不留半成品。
#   编译源：先按平台交叉编译出 dist/bin/cmesh-<version>-<os>-<arch>，再组装。
```

产物：各平台二进制 + 同名 `.tar.gz`（内含二进制、installer、LICENSE）+ `install.sh`
+ `SHA256SUMS`（覆盖除自身以外的全部产物，可用 `shasum -a 256 -c SHA256SUMS` 校验）。

> **Windows 资产带 `.exe` 后缀**：`cmesh-v1.0.0-windows-amd64.exe`。
> `mkrelease` 与 `packaging/install.sh` 都按这个约定工作，Windows 的 `latest`
> 别名是 `cmesh-latest-windows-amd64.exe`。

> **`cmesh-latest-<os>-<arch>` 是发布时的别名**：`mkrelease` 除了版本化文件名
> （`cmesh-v1.0.0-linux-amd64`），还会为每个平台产出一份 `cmesh-latest-<os>-<arch>`
> 副本——GitHub 的 `releases/latest/download/<name>` 只认名字里带 `latest` 的资产，
> 有了这个副本，等正式 release 发布后 `latest` 地址就能直取。
> **注意**：该地址只在**存在非 prerelease 的正式 release** 时才可用；
> 当前只有 prerelease（最新 `v1.0.0-rc5`），所以 §1 走的是版本化地址。


## 2. 三步组网

> **旗标与位置参数**：口令类旗标（`--passphrase` / `--account-passphrase` /
> `--device-passphrase`）在非交互环境必填，否则命令会等口令直到 EOF 而失败；
> **位置参数一律放最后**（`cmesh join <invite>` 的邀请串、`msg`/`send-to`/
> `mesh ping` 的设备 ID 都在旗标之后）。

```bash
# ① 锚点机器（通常是那台有公网 IP 的服务器）
cmesh init --passphrase <口令>                       # 生成本机身份（私钥加密存储在本机）
cmesh account create --passphrase <口令>             # 生成团队账号密钥（只放最信任的机器上）
cmesh account device-add --device-passphrase <口令> --account-passphrase <口令>
cmesh serve-discovery --addr 0.0.0.0:18090 --announce <公网IP>:18090 \
    --device-passphrase <口令> --account-pub <账号公钥> --panel
#   --account-pub：让锚点能验证成员证书与团队凭证（`cmesh account show` 打印）
#   --panel：开启可视化面板（终端会打印面板地址与令牌）；页面本身是磁盘上的
#     Web 层，要能打开 /panel 还需装好它——见下方「面板与 Web 层」

# ② 另一台机器（容器、受限沙箱都行）—— 方式 A：团队凭证，一条命令入网
cmesh join --cred <凭证串> --device-passphrase <口令> --listen 0.0.0.0:18090
#   凭证串由锚点机器 `cmesh cred create --disc <锚点IP>:18090 --ttl 24h \
#     --max-devices 10 --account-passphrase <口令>` 打印（一行，cmesh1. 开头）。
#   注意：锚点必须带 --account-pub 启动，否则准入端点不开启（join 会收到 404）。
#   凭证串等价于「入网资格」，所以别把它留在命令行里（同机任何用户都能从
#     /proc/<pid>/cmdline 读到）。三个来源，优先级从高到低：
#       --cred-file <文件>   最强：文件可由 systemd LoadCredential 私有交付
#       --cred <串>          次之：命令行上明确敲进去的选择
#       CMESH_CRED=<串>      最弱：环境变量，同 uid 进程可见
#     读不到文件（或文件是空的）就是错误，不会退回别的来源——那会悄悄用
#     **另一把**凭证入网。CMESH_CRED 只在没有邀请串、也没有 --cred/--cred-file
#     时才被读取，所以全局导出它不会弄坏邀请串路径。

# ②' 方式 B：逐台审批（邀请串路径）
cmesh init --passphrase <口令>
cmesh show-pub --device-passphrase <口令>            # 把本机公钥给账号持有方
# 账号持有方执行：签发证书后，把证书文件放进锚点的 <state>/certs/ 目录
cmesh account authorize --pub <对端公钥> --account-passphrase <口令>
cmesh join --listen 0.0.0.0:18090 --device-passphrase <口令> <invite-string>
#   邀请串由 `cmesh invite --state <目录> --disc 127.0.0.1:18090 \
#     --account-passphrase <口令>` 打印；它必须放在旗标之后
#   （锚点地址是私网/回环地址时，这条 join 还要带上下文里的
#     CMESH_ALLOW_PRIVATE_DISCOVERY=1——见下方「私网 / 回环锚点」）
```

`cmesh join` 加入并常驻，持续打印实时成员视图。

> **状态目录**：以上命令默认用 `~/.cmesh`；想放别处，每个命令都要带 `--state <目录>`
>（`cmesh account show` 用 `--state`，`cmesh invite` 也用——漏一个就会去读默认目录，
> 报「account.json not found」）。

### 私网 / 回环锚点：`CMESH_ALLOW_PRIVATE_DISCOVERY`

发现地址默认只接受公网 IP——解析到回环、私网（10/8、172.16/12、192.168/16）、
链路本地的发现源一律被拒。这是一条 SSRF 防线：发现地址是操作员敲进命令行的，
默认不许它指向本机或内网。锚点跑在私网或本机上时，成员会在第一关就死掉：

```
cmesh: could not enroll at the discovery node: disallowed host "127.0.0.1"
```

唯一的开关是**环境变量**（不是旗标——join、msg、send-to、run、mesh ping 每
条命令各自解析旗标，而这个开关要对所有拨锚点的命令生效）：

```bash
CMESH_ALLOW_PRIVATE_DISCOVERY=1 cmesh join --cred <凭证串> --device-passphrase <口令> --listen 0.0.0.0:18090
```

取值 `1` / `true` / `yes` / `on`（大小写不敏感）；只放在**拨锚点的那一侧**
（成员进程），锚点自己不需要。实测：

| 写法 | 结果 |
|---|---|
| 不设开关，发现地址 `127.0.0.1:18090` | rc=1，`disallowed host "127.0.0.1"` |
| 设开关，发现地址 `127.0.0.1:18090` | 正常入网，成员视图上线 |
| 设开关，发现地址写 `localhost` | 仍被拒（`disallowed host "localhost"`）——写 IP，别写这个名字 |

把开关想成「这张网就跑在私网里」的总闸：开着它，解析到回环/私网/链路本地的
发现地址都会被接受，**同网段的任何一台机器都可以是那个地址背后的锚点**。
保留段与文档段地址（TEST-NET、240.0.0.0/4、100.64.0.0/10 等）即使开了开关
也依旧被拒。不要在一台同时要连公网锚点的机器上全局导出它。

### 面板与 Web 层（`--panel` + `--web-root`）

`--panel` 打开两样东西：面板的数据端点 `/api/mesh`（令牌鉴权），和 `/panel`
这个页面路由。页面本身不在二进制里——Web 层是磁盘上的一个目录
（`index.html` + `panel-lite.html` + `assets/`），锚点按这个优先级找它：

1. `--web-root <目录>`（旗标）
2. `CMESH_WEB_ROOT` 环境变量（systemd 场景：路径、令牌都不进命令行）
3. 可执行文件同目录下的 `web/`（自动探测）

三个都没有也能启动：`/panel` 会回一张诚实的 404 JSON
（`web_ui_not_installed`），组网与 `/api/mesh` 照常。补装 Web 层**不需要重启**
（伺服层按请求重读磁盘）。注意：404 文案会提示用一个安装旗标装 Web 层，**那个
旗标目前并不存在**（两层安装器还在设计稿阶段，见
`docs/design/TWO-LAYER-INSTALL.md`）；现在装 Web 层的途径就是上面三个来源之一。

发布页目前没有打包好的 Web 层资产，自己构建一份：

```bash
git clone https://github.com/muzimu217/container-mesh
cd container-mesh/web && npm ci && npm run build     # 产物在 web/dist/
# 然后把锚点命令加上： --web-root /路径/container-mesh/web/dist
```

装好后的验收（在锚点本机）：

```bash
curl -s -o /dev/null -w '%{http_code}\n' -L http://127.0.0.1:18090/panel      # 200（308 → /panel/）
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18090/panel-lite    # 200
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:18090/api/mesh      # 401（无令牌）
curl -s -o /dev/null -w '%{http_code}\n' -H 'X-Panel-Token: <令牌>' \
    http://127.0.0.1:18090/api/mesh                                            # 200
```

令牌来源：`--panel` 不带 `--panel-token` 时生成一个并在 stderr 打印**一次**；
正式部署用 `--panel-token-file` 或 `CMESH_PANEL_TOKEN`——别把令牌放进命令行，
同机任何用户都能从 `/proc/<pid>/cmdline` 读到它。

读取按来源 IP 限速（`/api/mesh` 与 `/api/probe` 合计一个预算）：带对令牌的读取
240 次/分钟/IP（面板每 5 秒轮询一次 = 12 次/分钟，预算是它的 20 倍，正常面板
碰不到）；错误令牌的尝试另有更紧的 10 次/分钟/IP。超限回 429，带 `Retry-After`，
正文说明是哪个预算（`too many requests` = 读取超了，`too many failed token
attempts` = 令牌错得太多）；拒绝只记来源 IP 与原因，日志里没有令牌。

## 3. 网里能做什么

> **设备 ID 放最后**：这些命令的位置参数是设备 ID，写在旗标前面会被当成
> 未知旗标（`rc=2`）。

| 动作 | 命令 | 说明 |
|---|---|---|
| 看全网 | `cmesh serve-discovery --panel` | 驾驶舱面板（3D 名册视图、成员名册、四维状态核验）；离线设备**保留在名册里**，不除名。极简版在 `/panel-lite` |
| 看状态 | `cmesh status --json --device-passphrase <口令>` | 读取已验证名册；默认 reachability 为 `unknown`，不会把端点候选当成已拨通。加 `--probe <deviceID>` 才执行一次真实 mTLS/QUIC 直连探针，输出 `direct` 或 `degraded` 与失败原因；当前不伪造 `relay-only` |
| 测延迟 | `cmesh mesh ping --device-passphrase <口令> --count 10 --interval 100ms <deviceID>` | QUIC echo RTT，最小 100ms 间隔，最多 1000 包，输出丢包与 p50/p95；非 ICMP；直连优先，直连不可达自动走中继干道（末尾标明 `link=direct` / `link=relay via=<设备ID>`） |
| 测吞吐 | `cmesh bench --device-passphrase <口令> --size 100MB --rate 0 <deviceID>` | 独立吞吐测试流，双向；不写业务文件，QUIC 重传计数不可观测时明确输出 `n/a`；与 ping 同一套直连优先路由，经中继时输出 `link=relay` |
| 发消息 | `cmesh msg --device-passphrase <口令> --text "…" <deviceID>` | 对端常驻进程实时打印 |
| 传文件 | `cmesh send-to --device-passphrase <口令> --file PATH <deviceID>` | 流式传输（直连优先，不通走中继），sha256 校验；**仅常规文件** |
| 传目录 | `cmesh send --relay ws://<锚点>:18090/ws --code <配对码> --file DIR` / `cmesh recv --relay ws://<锚点>:18090/ws --code <配对码> --out DIR` | 走 relay 配对通道：目录按 tar 打包，权限逐位保留（0700 不会被放宽成 0755）。脚本化用法加 `--stay=false`——校验完成即自行退出（布尔旗标取值必须用 `=`，`--stay false` 会被拒绝为 rc=2） |
| 远程诊断 | `cmesh run <deviceID> @info` | 内置只读动词（`@info/@disk/@mem/@cat/@ls`），退出码透传 |
| 远程执行 | `cmesh exec --device-passphrase <口令> <deviceID> -- <程序> [参数…]` | 在成员上起一个程序，stdout、stderr、退出码原样返回。对端没有 shell，参数按原样传入；子进程拿不到本机的 cmesh 密钥变量。`--timeout` 只管连接，不限制命令运行多久。直连不通时走中继 |

> 远程执行默认对已入网的成员开放（入网即授予，同 Tailscale SSH 的信任形态）。要关掉，给 `join` 和 `serve-discovery` 加 `--no-exec`：成员照常收消息、收文件，但每条远程命令都以退出码 126 拒绝。命令白名单、执行前逐次确认、交互终端还没有做。

## 4. 现在的状态

**已实测通过**（多环境交叉验证；每条都可在 `docs/ROUND-LOG.md` 查到记录）：

- 端到端组网：三台设备互相可见、互拨、互传（100 MB 实测 72.3 MB/s；**测量条件：回环、Mac、Round 99 时代**——当前口径见 `docs/DEV-KPI.md`：中转持续平均 73.8 MiB/s、直连 Linux 回环 604–638 MiB/s（GSO）、真 WAN 单流受拥塞窗限制见 PLAN §8）
- 成员离线/上线可见性：秒级收敛（实测：掉线 0.1–0.2s、恢复 ≤8.1s——面板 online 计数判定，Round 56–58 真机网，见 `docs/DEV-KPI.md` 与 `docs/ROUND-LOG.md`；优雅下线另有 1128ms 真实公网实测 + CI 硬断言 `internal/discovery/leave_test.go`）
- 中继兜底：直连不可达的成员经干道中转——锚点 `--relay-trunk` 开启，成员
  `--relay-trunk <地址> --relay-trunk-id <干道设备ID>` 挂载；`mesh ping`/`bench`
  /`send-to` 都能在中继路径上工作（ping 标 `link=relay via=<干道设备ID>`，
  bench 标 `link=relay`；真机两跳记录见 `docs/ROUND-LOG.md`）
- 面板：401/200 鉴权正确、**零外部引用**（构建产物在磁盘 Web 层，二进制零内嵌）、上下线跟随秒级
- 目录传输权限语义：0755/0750/0700/0600/0400 与目录模式逐位保留
- 429 限流退避、握手错误文案、面板令牌鉴权：均已闭环

**开发分支的功能边界**：

- 组网直传已有 `.part`、偏移续发与整文件校验。中转续传、从其他设备拉取文件，以及源文件改变后的恢复策略仍在完善。配对传输 `send` / `recv` 使用另一套协议。
- 一机多网允许逐网接入中转。多网共用入站端口、同网多锚点自动选优都没有交付。见[版本与使用条件](docs/PRODUCT.md#版本边界)。

### ★ 本地跑全量测试：`-p 4`，不要照抄 CI 的命令行

CI 跑的是 `go test ./... -race -count=1`（全并行）。**CI runner 只有 2–4 核，
所以那条命令在 CI 上等价于 `-p 4`** —— 而在一台多核机器上照抄它，得到的**是另一个压力口径**。

`internal/mesh` 里有一族测试的预算只有 15–20 秒（`quicTransportHandshakeTimeout=15s`、
`quicHandshakeTimeout=20s`，见 `internal/mesh/direct.go`）。全并行会把这些预算挤掉，
表现是**拨号超时**；而且**每次红的测试名都不一样**（红在谁身上取决于谁先撞上预算），
所以它看着像回归，其实不是。

⇒ **本地跑全量：`go test ./... -race -count=1 -p 4`**（仓库的 `tests/run-tests.sh` 已经带 `-p 4`）。
⇒ **真红了的鉴别顺序是固定的**：看进程表 → 看容器表 → 看那条测试在等什么 → 对照 base。
- 桌面 / 手机 App：方案已定（[APP-PACKAGING.md](docs/design/APP-PACKAGING.md)），**尚无安装包**
- 图形界面为**驾驶舱**（按已验收原型实现，3D 名册视图）+ 轻量版 `/panel-lite`

**关于「零入站端口」**：这句话描述的是**客户端**：成员设备只出站连到发现节点，
不需要为入网开任何端口。锚点本身要开一个端口（发现与成员流走 TCP，直连走同一
端口号的 UDP），这是它作为入网点的代价——不开放锚点端口的网络只能靠他人中转。


## 5. 文档

| 你想… | 读 |
|---|---|
| **知道现在做到哪了、下一步做什么** | [docs/PLAN.md](docs/PLAN.md)（唯一计划文档） |
| 知道这是不是你要的产品 | [docs/REQUIREMENTS.md](docs/REQUIREMENTS.md) |
| 了解四层架构 | [docs/DESIGN.md](docs/DESIGN.md) |
| 看当前代码怎么串起来 | [docs/design/ARCHITECTURE-MAP.md](docs/design/ARCHITECTURE-MAP.md) |
| 验收怎么验、结果是什么 | [docs/design/M4-ACCEPTANCE.md](docs/design/M4-ACCEPTANCE.md) |
| 跨平台 App 方案 | [docs/design/APP-PACKAGING.md](docs/design/APP-PACKAGING.md) |
| 部署一台锚点 | [deploy/MESH-NET.md](deploy/MESH-NET.md) |
| 当前开发与平台 KPI | [docs/DEV-KPI.md](docs/DEV-KPI.md) |
| 每日项目进度看板 | [docs/project-dashboard.html](docs/project-dashboard.html) |
| 技术决策历史（含被否决的方案） | [docs/decisions.md](docs/decisions.md) |
| 每轮实测报告 | [docs/ROUND-LOG.md](docs/ROUND-LOG.md) |
| **全部文档索引（唯一入口）** | [docs/README.md](docs/README.md) |

## 6. 安全边界（诚实版）

- 身份即设备密钥：Ed25519 密钥就是 TLS 证书，无 CA、无主机名校验
- 发现节点**受信任在线，但不被信任诚实**：它可以拒绝服务，但不能伪造成员
  （证书由账号私钥签发，客户端逐个校验）
- 成员视图里的「在线」「有端点」「已拨号成功」是三件不同的事，UI 不会混为一谈
- 面板与名册里关于成员环境的信息（是否 root、能否开 TUN、容器运行时等）是
  成员进程对**自身环境**的自报（随签名的 announce 传播）；网络无法核验一台
  成员自述的权限——把它当成员自证，不是事实核验。「零 root」说的是产品进程
  自身以普通用户权限运行，不依赖成员的自述
- 加密分两层：每跳会话 TLS + 端到端签名帧，中转节点看不到内容
- 面板的数据接口需要令牌；**未配置令牌的节点根本不会挂载面板路由**

## 7. 许可

AGPL-3.0-or-later。见 [LICENSE](LICENSE)。

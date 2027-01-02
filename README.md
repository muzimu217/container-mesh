[English](#english) · [简体中文](#简体中文)

# container-mesh (cmesh)

## English

**container-mesh (cmesh) is a self-hosted network for containers, cloud agents and the hosts around them.** It is for people whose machines have no public IP, no root and no inbound port but still need to pass files, exchange messages and run programs on each other.

One network joins containers and hosts wherever they run, with no public IP, root or inbound port. A host with a public address is the anchor; everything else is outbound-only. When a direct link is not possible, traffic takes the anchor's relay trunk.

It is not a VPN. It does not take over system routes, `ping` and `ssh user@host` do not reach another member, and reaching a service means using one of its subcommands or a port forward.

### Features

- **Runs unprivileged.** A plain user inside a container is enough: no root, no TUN, no `CAP_NET_ADMIN`.
- **Members are outbound-only.** A container with no inbound port joins and is reached through the relay trunk, so files, messages and commands reach it too.
- **Direct first, relayed as the fallback.** Two members that can reach each other use a peer-to-peer QUIC link; otherwise the anchor's trunk forwards the traffic.
- **You own the roster.** The anchor runs on your machine. A team credential admits a device with one command, and revoking the credential takes out every device that joined with it.
- **Files, messages and remote commands.** `send-to` (sha256-verified, resumed after an interruption on a direct link), `msg` and `exec` (stdout, stderr and exit code come back unchanged). `--no-exec` makes a member refuse remote commands while files and messages still arrive. `update` tells a member (started with `--update-ack`) to update its own binary to a release version: it fetches the release, verifies the checksums, swaps and restarts under its supervisor.
- **The relay reads no content.** Every hop is TLS and the payload is sealed end to end; the trunk forwards records it cannot open.

### Quick start

The current pre-release is `v1.0.0-rc7` (2026-12-22). Its binaries are under `https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc7/` as `cmesh-v1.0.0-rc7-<os>-<arch>` (`.exe` appended on Windows), next to `SHA256SUMS`; check the file with `sha256sum -c SHA256SUMS --ignore-missing` (`shasum -a 256 -c` on macOS), then put it on your `PATH`.

On the anchor, create the device identity and the account key once (the commands prompt for the passphrases):

```bash
cmesh init --state "$STATE"
cmesh account create --state "$STATE"
cmesh account device-add --state "$STATE"
cmesh account show --state "$STATE"
cmesh cred create --state "$STATE" --disc "$PUBLIC_IP:18090"
```

`account show` prints the account public key on its `pubkey.b64` line, `account device-add` prints the anchor's device ID, and `cred create` prints the credential that members join with; save that last line to a file.

Then one command per role, each of which keeps running:

```bash
# anchor: the host with a public address
cmesh serve-discovery --state "$STATE" --addr 0.0.0.0:18090 --announce "$PUBLIC_IP:18090" --device-passphrase "$PASSPHRASE" --account-pub "$ACCOUNT_PUB" --relay-trunk

# member: every other machine, outbound only
cmesh join --state "$STATE" --cred-file "$CRED_FILE" --device-passphrase "$PASSPHRASE" --relay-trunk "$PUBLIC_IP:18090" --relay-trunk-id "$ANCHOR_DEVICE_ID"
```

The variables are yours to fill in: `STATE` is the state directory, `~/.cmesh` by default (mount it in a container, since the device identity lives there); `PUBLIC_IP` is the anchor's public address, `PASSPHRASE` the device passphrase of that machine, `ACCOUNT_PUB` the account public key, `CRED_FILE` the file holding the credential, and `ANCHOR_DEVICE_ID` the anchor's device ID.

`--relay-trunk` is what lets the anchor relay for outbound-only members. It defaults to 20 concurrent relays and 50 MiB/s of forwarding (`--relay-max-streams`, `--relay-max-bytes-per-sec`). If you lower the rate, one thing to know: on 2026-12-17 a transfer resumed right after an interruption was refused on a trunk limited to the 2 MiB/s test setting, with `this node's forwarding budget is spent; try another relay`, and the retry succeeded once the budget refilled. The default 50 MiB/s does not run into it.

A passphrase can also be supplied through `CMESH_PASSPHRASE`, which keeps it off the command line. For an anchor on a private network or on localhost, set `CMESH_ALLOW_PRIVATE_DISCOVERY=1` on the member side. The full sequence, the systemd units and private deployments are in [deploy/MESH-NET.md](deploy/MESH-NET.md); the documentation index is [docs/README.md](docs/README.md).

### Dashboard and login

`--panel` on the anchor serves the dashboard; scripts and monitors read the API with `X-Panel-Token` (`--panel-token-file` or `CMESH_PANEL_TOKEN`; without a token flag, `--panel` prints a generated token to stderr once). For browser login, add `--panel-password-file <file>` (requires `--panel`): that mounts `POST /api/login` and `/api/logout`, the panel page then takes the password, and `/api/mesh` and `/api/probe` accept either the session cookie or `X-Panel-Token` — the two channels do not interfere.

The password is read from the file only — there is no `--panel-password` flag and no environment variable, for the same reason as `--panel-token-file`: the command line lands in `/proc/<pid>/cmdline` and the environment in `/proc/<pid>/environ`, both readable by other users of the host. A group- or world-readable file refuses to start (`chmod 600`; Windows has no permission bits and skips the check); a password without `--panel` also refuses to start. On success the browser holds a `cmesh_panel_session` cookie (HttpOnly; SameSite=Lax; Path=/; 7 days; Secure only under TLS — set in plain HTTP the browser rejects it, and the cookie then travels unencrypted, so prefer `--tls-cert/--tls-key` or a reverse proxy). Logout is idempotent and the session table is in memory: **after an anchor restart, browsers log in again**. Reads are rate-limited per source IP; wrong-token attempts and wrong-password logins share one budget, and the 429 body names which one.

### How it works

Each device generates an Ed25519 key pair; the public key is its identity and derives a 16-character device ID, and device certificates are signed by your account key. Members connect out to the anchor, which keeps the roster, the liveness state and the endpoints, and every member view is verified against the account public key, so the anchor can refuse service but cannot invent a member. Data takes a peer-to-peer QUIC link when both ends are reachable and the anchor's relay trunk when they are not, sealed end to end so the trunk only sees ciphertext.

```
                  host with a public address
+----------------------------------------+
| anchor: serve-discovery --relay-trunk  |
| roster, liveness, endpoints        TCP |
| direct link and relay trunk        UDP |
+-----------------+----------------------+
                  | outbound only (TCP + UDP)
     +------------+------------+
     |            |            |
[container]  [agent sandbox]  [your servers]
no root, no  outbound only     join
inbound port

container <== direct QUIC ==> anchor          when UDP reaches the anchor
container <== trunk via the anchor ==> agent  when the two ends cannot reach each other
```

### Use cases

The first two are who it is built for; the third is one concrete use case.

- **Low-privilege containers.** Pods, managed containers and sandboxes run without root, TUN or an inbound port. One `join` process under a plain user puts the container on the network, and the trunk is how the others reach it. A container that only receives files and messages starts with `--no-exec`.
- **Cloud agent containers.** The agent in a cloud container and your own computer are on the same network. The agent sends results back with `send-to`; the computer starts a program on a trusted machine with `exec` and gets its output and exit code back.
- **Your own servers as a probe (worked example).** Run a member on each server and check them from any other member: `cmesh status` for who is online, `cmesh mesh ping --device-passphrase "$PASSPHRASE" --count 10 "$DEVICE_ID"` for latency, `cmesh run --device-passphrase "$PASSPHRASE" "$DEVICE_ID" @disk` for disk usage. Flags go before the device ID. A member accepts remote commands from every member by default, `exec` and the read-only verbs alike, so keep this network to devices you trust. On the development branch `@cat`/`@ls` read only inside the member's share root and `--no-exec` turns the verbs off as well; `v1.0.0-rc5` has neither, so there `--no-exec` refuses `exec` only.

### Platforms and languages

- Binaries for Linux, macOS and Windows on amd64 and arm64: one static executable, no CGO, no runtime dependencies.
- Written in Go 1.24. The command line output is mostly English. The panel has a language switch: Chinese and English in `v1.0.0-rc5`, with Japanese, Spanish and traditional Chinese added on the development branch.
- Members need outbound TCP to the anchor for discovery and the member stream, and UDP for the data channel (direct links and the relay trunk). Where only TCP gets out, a member still joins, but `mesh ping`, `run`, `exec` and `send-to` do not work; files can go through the WebSocket pairing commands `send`/`recv` instead.

### License

AGPL-3.0-or-later. See [LICENSE](LICENSE).

---

## 简体中文

**container-mesh（cmesh）是一张自托管的网，把容器、云端 Agent 和它们周边的主机连在一起。** 给这样的人用：机器没有公网 IP、没有 root、没有入站端口，但需要它们互传文件、互发消息、在对方上面跑程序。

一张网连起各处容器与主机，不需要公网 IP、root 或入站端口。有公网的主机做锚点，其余全部出站。直连不通时走中转干道。

它不是 VPN。不接管系统路由，`ping` 和 `ssh user@host` 到不了另一台成员，访问上面的服务要走它的子命令或端口转发。

### 核心特性

- **普通用户就能跑。** 容器里一个普通用户身份就够：不需要 root、TUN 或 `CAP_NET_ADMIN`。
- **成员只出站。** 没有入站端口的容器照样入网，经中转干道被访问，文件、消息和命令都能到达它。
- **能直连就直连，不通走中转。** 两端能互通时走点对点 QUIC；否则由锚点的干道转发。
- **名册归你管。** 锚点跑在你自己的机器上。一条团队凭证让一台设备一条命令入网；吊销凭证，用它入网的设备一起出局。
- **文件、消息、远程命令。** `send-to`（sha256 校验，直连中断后可续传）、`msg`、`exec`（stdout、stderr、退出码原样返回）。`--no-exec` 让成员拒收远程命令，文件和消息照收。`update` 让一个成员（以 `--update-ack` 启动）把自己的二进制更到某个发布版本：成员自取发布资产、校验清单、换装后交监督者重启。
- **中转看不到内容。** 每一跳都是 TLS，载荷端到端加密；干道只转发它打不开的记录。

### 快速开始

当前预发布版是 `v1.0.0-rc7`（2026-12-22）。二进制在 `https://github.com/muzimu217/container-mesh/releases/download/v1.0.0-rc7/`，文件名是 `cmesh-v1.0.0-rc7-<os>-<arch>`（Windows 带 `.exe` 后缀），旁边有 `SHA256SUMS`；用 `sha256sum -c SHA256SUMS --ignore-missing` 核对（macOS 用 `shasum -a 256 -c`）后放到 `PATH` 上。

锚点上先把设备身份和账号密钥各建一次（这几条命令都会提示输入口令，`account device-add` 要设备和账号两个）：

```bash
cmesh init --state "$STATE"
cmesh account create --state "$STATE"
cmesh account device-add --state "$STATE"
cmesh account show --state "$STATE"
cmesh cred create --state "$STATE" --disc "$PUBLIC_IP:18090"
```

`account show` 在 `pubkey.b64` 行打印账号公钥，`account device-add` 打印锚点的设备 ID，`cred create` 打印成员入网用的凭证串；最后这一行存成文件。

然后每个角色一条常驻命令：

```bash
# 锚点：有公网 IP 的那一台
cmesh serve-discovery --state "$STATE" --addr 0.0.0.0:18090 --announce "$PUBLIC_IP:18090" --device-passphrase "$PASSPHRASE" --account-pub "$ACCOUNT_PUB" --relay-trunk

# 成员：其余每一台，全部出站
cmesh join --state "$STATE" --cred-file "$CRED_FILE" --device-passphrase "$PASSPHRASE" --relay-trunk "$PUBLIC_IP:18090" --relay-trunk-id "$ANCHOR_DEVICE_ID"
```

变量换成你的值：`STATE` 是状态目录，默认 `~/.cmesh`（容器里要挂出来，设备身份存在里面）；`PUBLIC_IP` 是锚点的公网 IP，`PASSPHRASE` 是这台机器设备身份的口令，`ACCOUNT_PUB` 是账号公钥，`CRED_FILE` 是存凭证串的文件，`ANCHOR_DEVICE_ID` 是锚点的设备 ID。

`--relay-trunk` 让锚点替只出站的成员中转，默认同时 20 条流、转发 50 MiB/s（`--relay-max-streams`、`--relay-max-bytes-per-sec`）。把速率调低时有一处要留意：2026-12-17 的一次运行里，干道限到测试用的 2 MiB/s 档时，传输中断后立即续传被拒，报 `this node's forwarding budget is spent; try another relay`，等预算回满再试就成功。默认的 50 MiB/s 档不会遇到。

口令也可以用环境变量 `CMESH_PASSPHRASE` 给，不进命令行。锚点在私网或本机时，成员一侧要设 `CMESH_ALLOW_PRIVATE_DISCOVERY=1`。完整流程、systemd 单元和私网部署见 [deploy/MESH-NET.md](deploy/MESH-NET.md)，文档索引见 [docs/README.md](docs/README.md)。

### 面板与登录

锚点加 `--panel` 起面板；脚本与监控用 `X-Panel-Token` 读 API（`--panel-token-file` 或 `CMESH_PANEL_TOKEN`；不带令牌旗标时 `--panel` 生成一个并在 stderr 打印**一次**）。浏览器登录：再加 `--panel-password-file <文件>`（需配合 `--panel`），`/api/login` 与 `/api/logout` 才会挂载，面板页面即可用密码登录。密码**只从文件读**——没有 `--panel-password` 旗标、没有环境变量，理由与 `--panel-token-file` 相同：命令行进 `/proc/<pid>/cmdline`，环境进 `/proc/<pid>/environ`，同机用户都能读。文件组/其他位可读会拒绝启动（`chmod 600`；Windows 无此权限位，跳过该检查）；只配密码不开 `--panel` 同样拒绝启动。

登录成功后浏览器拿到 `cmesh_panel_session` 会话 cookie（HttpOnly；SameSite=Lax；Path=/；7 天；Secure 仅在 TLS 下置位——明文 HTTP 下置了浏览器会拒收，也因此该部署下 cookie 随明文传输，建议 `--tls-cert/--tls-key` 或反代）。之后 `/api/mesh` 与 `/api/probe` 同时认 cookie 与 `X-Panel-Token`，两条通道互不影响。登出幂等：删服务端会话 + 过期 cookie，不花预算。会话表在内存里，**锚点重启后浏览器需要重新登录**。读取按来源 IP 限速：错误令牌的尝试与密码错的登录**共享同一个预算**，超限回 429 带 `Retry-After`，正文说明是哪个预算，日志里没有令牌也没有密码。

### 工作原理

每台设备生成一对 Ed25519 密钥，公钥就是身份并派生出 16 位设备 ID，设备证书由你的账号密钥签发。成员出站连到锚点，锚点保存名册、在线状态和端点，每份成员视图都按账号公钥逐张校验，所以锚点能拒绝服务，但伪造不出一个成员。两端可达时数据走点对点 QUIC，不可达时走锚点的中转干道，内容端到端加密，干道只看得到密文。

```
                  有公网 IP 的主机
+----------------------------------------+
| 锚点：serve-discovery --relay-trunk    |
| 名册、在线状态、端点        TCP        |
| 直连与中转干道            UDP          |
+-----------------+----------------------+
                  | 成员只出站（TCP + UDP）
     +------------+------------+
     |            |            |
[低权限容器] [云端 Agent 容器] [自有服务器]
无 root、无   只出站            join
入站端口

低权限容器 <== 直连 QUIC ==> 锚点          UDP 能到锚点时
低权限容器 <== 经锚点的中转干道 ==> Agent  两端互相够不到时
```

### 适用场景

前两类是主要面向的用户，第三类是一个具体用例。

- **低权限容器。** K8s Pod、托管容器、沙箱都在没有 root、TUN、入站端口的条件下跑。以普通用户跑一个 `join` 进程就在网里，别人经中转干道访问它。只收文件和消息的容器加 `--no-exec`。
- **云端 Agent 容器。** 云容器里的 Agent 和你自己的电脑在同一张网里。Agent 用 `send-to` 把结果送回电脑；电脑用 `exec` 在可信机器上起一个程序，拿回输出和退出码。
- **自有服务器探针（用例）。** 每台服务器跑一个成员，在任意一台成员上巡检：`cmesh status` 看谁在线，`cmesh mesh ping --device-passphrase "$PASSPHRASE" --count 10 "$DEVICE_ID"` 看延迟，`cmesh run --device-passphrase "$PASSPHRASE" "$DEVICE_ID" @disk` 看磁盘。旗标写在设备 ID 前面。成员默认接受网内任何成员的远程命令，`exec` 和只读动词都一样，所以这张网里只放可信设备。开发分支上 `@cat`、`@ls` 只能读成员的分享目录，`--no-exec` 也会连动词一起关掉；`v1.0.0-rc5` 这两样都还没有，那里的 `--no-exec` 只拒绝 `exec`。

### 平台与语言

- Linux、macOS、Windows，各有 amd64 与 arm64 的二进制：单个静态可执行文件，无 CGO、无运行时依赖。
- Go 1.24 编写。命令行输出以英文为主。面板可以切换语言：`v1.0.0-rc5` 里是中文和英文，开发分支又加了日语、西班牙语和繁体中文。
- 成员需要出站 TCP 连锚点（发现与成员流），数据通道（直连与中转干道）走 UDP。只放行 TCP 出站的环境可以入网，但 `mesh ping`、`run`、`exec`、`send-to` 走不通；文件可以改走 WebSocket 配对命令 `send`/`recv`。

### 许可

AGPL-3.0-or-later。见 [LICENSE](LICENSE)。

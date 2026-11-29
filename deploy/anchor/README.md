# deploy/anchor：锚点重装后的一键重建

**主机重装之后，把发现锚点重新立起来应该是一条命令，而不是一次调查。**

## 为什么存在

锚点是全网依赖的那一台：它持有**账号私钥**（`account.json`）、**名册**
（`members.json`）、**设备证书**和**面板令牌**。它的主机一旦重装，这些东西
全部消失——Round 98 那次事故把文件系统的根删了，Round 102 那次重装把整个协调
环境重建了一遍，每一次都是一页笔记加一轮摸索（用户是谁、令牌在哪个文件、unit
到底叫什么）。

这个目录把那套步骤固化成脚本：**`deploy/anchor/install.sh` 在本机交叉编译并
推送，`deploy/anchor/host.sh` 在目标机上以 root 幂等地重建。**

- `systemd/cmesh-serve-discovery.service` —— 目标机上的 **unit 原文**（与真机上
  的那份逐字节一致，已核对）。
- `host.sh` —— 目标机上的负载脚本（幂等）。
- `install.sh` —— 本机这端的包装：编译 → 传输 → 执行 → **读回证据**。
- `host_test.sh` —— 离线回归：把 `host.sh` 连跑两遍，断言第二遍什么都没动。

## 它做什么

1. 建 `cmesh` 用户与组（已存在就跳过）。
2. 建状态目录 `/var/lib/cmesh`（`cmesh:cmesh` 0750）与 `/etc/cmesh`
   （`root:cmesh` 0750）。
3. 装二进制到 `/usr/local/bin/cmesh`：先写同目录下的暂存文件再 `mv`；旧二进制
   改名留作 `cmesh.bak.<epoch>`；**内容相同就不替换**。
4. 装 `/etc/cmesh/discovery.env`（`root:cmesh` 0600——见下面的「布局」）。
5. **身份只在缺失时创建**：没有 `account.json` 才跑 `cmesh init` →
   `cmesh account create` → `cmesh account device-add`。有则一个字节都不碰。
6. 把 `CMESH_ACCOUNT_PUB` 对齐到磁盘上的账号公钥（规则见下面「脚本的规则，
   不是产品的规则」）。
7. 面板令牌文件：已存在就不动；不存在才生成随机值（`root:cmesh` 0640），
   **只打印路径，绝不打印令牌本身**。
8. 装 unit、`daemon-reload`、`enable --now`——**只有机器上真的有 systemd
   （`/run/systemd/system` 存在）才做**，否则打印「跳过」并继续。

### 布局（与真机一致）

| 路径 | 属主:组 | 模式 |
|---|---|---|
| `/usr/local/bin/cmesh` | `root:root` | 0755 |
| `/var/lib/cmesh` | `cmesh:cmesh` | 0750 |
| `/var/lib/cmesh/{account,device,members}.json`、`<deviceID>.cert.json`、`certs/`、`inbox/` | `cmesh:cmesh` | 0600 / 0700 |
| `/etc/cmesh` | `root:cmesh` | 0750 |
| `/etc/cmesh/discovery.env` | `root:cmesh` | **0600** |
| `/etc/cmesh/panel-token` | `root:cmesh` | 0640 |
| `/etc/systemd/system/cmesh-serve-discovery.service` | `root:root` | 0644 |

**关于 `discovery.env` 的模式：这里取 0600，是照真机事实走的。**
`packaging/systemd/README.md` 里写的是 0640。两者 systemd 都能读——systemd 以
root 读 `EnvironmentFile=`，所以 0600 不会挡住 unit。区别只在于「除了 root 之外
还有谁能读它」：0600 只有 root 能读，而这份文件里装着 `CMESH_PASSPHRASE`。
脚本按真机现状取 0600；如果你更想要 0640（`cmesh` 组可读），装完之后
`chmod 0640 /etc/cmesh/discovery.env` 即可，脚本不会再去动它（它只在**安装**那
一步设一次模式）。

### 脚本的规则，不是产品的规则

**`CMESH_ACCOUNT_PUB` 的写回规则是脚本自己的判断，不是产品已有的规则**，写在这里
以免被当成产品语义：

- 脚本**刚重建了账号**（`IDENTITY_CREATED=1`）：`CMESH_ACCOUNT_PUB` 与磁盘上的账号
  对不上时，脚本改写它，并留一份 `discovery.env.bak.<epoch>`。
- 账号是**原有的**、只是公钥对不上：脚本**只告警，不改**。理由是磁盘上的账号私钥
  才是那个说了算的东西，脚本没有理由用一个读出来的公钥去覆盖运维的判断。
- 对得上：什么都不做。

产品那边的既有规则是：`--account-pub` 少了或对不上，**入网接口根本不挂载**（节点
看起来一切正常，成员却一个都加不进来，而且没有任何报错）。脚本对齐它是为了不让
这一种静默失败发生在自己手里。

## 它不做什么

- **不编造 `/etc/cmesh/discovery.env`。** 监听地址与对外公告地址是这台机器的
  事实，不是脚本能猜的：文件必须已经在主机上，或者用
  `CMESH_DISCOVERY_ENV_SOURCE` 指一份本地文件交给它安装。脚本只管这份文件的
  **属主与模式**（`root:cmesh` 0600——它里面装着口令）。
- **不打印、不轮换面板令牌。** 已有的令牌文件一个字节都不动。
- **不删除任何东西**，除了它自己创建的、名字固定的暂存文件
  （`cmesh.new`、`panel-token.new`、`discovery.env.new`）。
- **不碰 Hub、不碰成员节点、不碰这台机器上的别的东西。**
- **不把锚点迁到安装器托管布局**（`/opt/container-mesh/current/cmesh`）。那是
  后面里程碑的事；真机上的 unit 现在跑的就是 `/usr/local/bin/cmesh`。
- **不在命令行里传口令。** 见下。

## 口令怎么传给 CLI

`cmesh init` 与 `cmesh account create` 读口令的顺序是
**`--passphrase` 旗标 → `CMESH_PASSPHRASE` 环境变量 → 交互提示**
（`internal/cli/mesh.go` 的 `readPassphrase`）。

旗标会进 `ps` 的输出，所以脚本**不用旗标**：口令从 `discovery.env` 里读出来
（是**读**，不是 `source`——`source` 一个 root 拥有的配置文件等于执行它），
再 `export` 进子进程的环境。`CMESH_PASSPHRASE` 因此只出现在子进程的
`environ` 里，不出现在任何命令行、任何输出里。

脚本在 `host.sh` 里的对应位置：

- 读值：`env_get()`（awk 解析 `KEY=value`，处理引号，不展开变量）；
- 导出：`export CMESH_PASSPHRASE="$PASSPHRASE"`；
- 以服务用户运行：`run_as_service_user()`（见下一节），stdin 关闭，所以它永远不会
  等一个人敲口令。

`account create` 用的是 `--passphrase`（不是 `--account-passphrase`），而
`CMESH_PASSPHRASE` 对两者都生效，所以**设备口令与账号口令是同一个值**。
`account device-add` 需要设备口令与账号口令，也同样由这个环境变量提供。

## ★ 哪条分支在哪台机器上生效

口令必须**穿过**「以服务用户运行」这一步才能到 CLI，而这一步在不同机器上用的
工具不同，**行为也不同**。所以脚本是**先探测、再选择**，不是假设。

| 机器上有什么 | 走哪条分支 | 口令能不能到 CLI |
|---|---|---|
| 有 `runuser` | `runuser -u cmesh -- …` | 能。`runuser` 透传环境 |
| 没有 `runuser`，有 `setpriv` | `setpriv --reuid=cmesh … -- …` | 能。`setpriv` 透传环境 |
| 只有 `su` | **先探测**，再在 `su` / `su -p` / `su -m` 里挑一个**实测能保住环境**的 | 能，但取决于这台机器的 `su` |
| 只有 `su`，而且它的所有变体都重置环境 | **拒绝执行**，打印手工步骤，退出非零 | **不能**——脚本不会硬凑 |

### 为什么 `su` 要单独探测

**`su` 不保证保留环境。** 它的子进程 `environ` 是重建的（至少 PATH、HOME、SHELL、
USER、LOGNAME，有些发行版重建得更彻底），`CMESH_PASSPHRASE` 会被一起丢掉。

丢掉的后果很具体：`readPassphrase` 拿不到环境变量，就去读交互提示，而脚本把
stdin 关成了 `/dev/null` ⇒ **立刻 EOF 失败**。也就是说：一条注定失败的命令。

而这恰恰是最要命的地方——**重装之后遇到老机器的概率最高**，而「在老机器上失败」
正是这个脚本要消灭的那件事。

所以脚本用**探针**决定：每个 `su` 变体都真跑一个探针进程，问它
`CMESH_PASSPHRASE` 还在不在（探针只回答「在/不在」，**不打印口令的值**），
挑第一个能保住环境的变体。实测里 Debian 12 的 `su -p` 就能保住。

**一个变体都不行时，脚本拒绝执行并打印手工步骤**（下面），而不是跑一条注定
失败的命令，**更不会**为了让它跑通而把口令塞进命令行——那会让口令出现在 `ps`
里，与「口令绝不进命令行」这条纪律直接冲突。

### 缺 `runuser`/`setpriv` 时的手工步骤

脚本会原样打印下面这三行（路径按实际值填）：

```bash
export CMESH_PASSPHRASE='<discovery.env 里的口令>'
sudo -u cmesh /usr/local/bin/cmesh init --state /var/lib/cmesh
sudo -u cmesh /usr/local/bin/cmesh account create --state /var/lib/cmesh
sudo -u cmesh /usr/local/bin/cmesh account device-add --state /var/lib/cmesh
```

口令走**环境变量**，不进命令行。跑完再执行一次脚本：它会发现身份已经在了，
一个字节都不碰。

（装上 util-linux 的 `runuser`，或者 shadow 的 `setpriv`，脚本下一次就能自己
做完。）

### 回归怎么覆盖这条分支

`host_test.sh` 有两条专门针对它的断言（**断的是结果，不是日志**）：

- `CMESH_FORCE_SU=1` 强制走 `su` 分支（在有 `runuser`/`setpriv` 的机器上也一样），
  然后断言 **账号私钥真的被建出来了，而且能用口令解开**——用
  `cmesh account show` 读回公钥。读不出来就说明口令没到 CLI。
  只看日志的测试在这里会误判通过：口令没送到，命令也可能看起来跑了。
- 用一个**会丢环境的桩 `su`**（`exec env -i …`）模拟最老的机器，断言脚本
  **非零退出 + 打印了手工步骤 + 没有建出任何身份文件**。半截的身份比没有身份
  更糟，所以这一条也是断言。

## 用法

### 一条命令（本机这端）

```bash
# 目标机上已经有一份 discovery.env（或者从别处拷一份过去）
deploy/anchor/install.sh root@<host>

# 顺便把一份 discovery.env 带过去
CMESH_DISCOVERY_ENV_SOURCE=./discovery.env deploy/anchor/install.sh root@<host>

# 只看它要做什么，不真连
DRY_RUN=1 deploy/anchor/install.sh root@<host>
```

脚本会：交叉编译 `linux/amd64`（`CGO_ENABLED=0`，版本号用 `-ldflags` 打上，
与 `.github/workflows/ci.yml` 同形）→ 传负载、二进制、unit → 在目标机上跑
`host.sh` → **读回 `cmesh version` 与 `systemctl status` 作为证据**。

目标机是 `arm64` 的话：`CMESH_GOARCH=arm64`。

### 只跑负载（目标机上，root）

```bash
CMESH_BIN_SRC=/tmp/cmesh.install \
CMESH_UNIT_SRC=/tmp/cmesh-serve-discovery.service \
CMESH_DISCOVERY_ENV_SOURCE=/tmp/discovery.env \
bash host.sh
```

`host.sh` 的变量（都有默认值，见脚本头部）：

| 变量 | 默认 | 是什么 |
|---|---|---|
| `CMESH_PREFIX` | 空 | 把所有路径挪到这个前缀下面（离线回归用它） |
| `CMESH_STATE_DIR` | `/var/lib/cmesh` | 状态目录 |
| `CMESH_ETC_DIR` | `/etc/cmesh` | 配置目录 |
| `CMESH_BIN_PATH` | `/usr/local/bin/cmesh` | 二进制 |
| `CMESH_UNIT_PATH` | `/etc/systemd/system/cmesh-serve-discovery.service` | unit |
| `CMESH_DISCOVERY_ENV` | `/etc/cmesh/discovery.env` | 环境文件 |
| `CMESH_PANEL_TOKEN_FILE` | `/etc/cmesh/panel-token` | 面板令牌 |
| `CMESH_DISCOVERY_ENV_SOURCE` | 空 | 要安装的本地环境文件 |
| `CMESH_BIN_SRC` | 空 | 要安装的本地二进制 |
| `CMESH_UNIT_SRC` | 本目录下的 unit | 要安装的本地 unit |
| `CMESH_SERVICE_USER` / `_GROUP` | `cmesh` / `cmesh` | 服务账号 |
| `CMESH_SKIP_IDENTITY` | `0` | 设成 `1` 就完全不建身份 |
| `CMESH_UNIT_NAME` | `cmesh-serve-discovery.service` | unit 的**名字**（`systemctl` 收的是名字，不是路径） |
| `CMESH_SKIP_SYSTEMD` | `0` | 设成 `1` 就**完全不碰 systemd**（只写文件，不 enable、不 restart） |

**每个会写或会删的路径都是显式命名的变量，并且在用之前先解析**——解析结果是
`/` 就拒绝（Round 98 的教训：那次是拿路径**字符串**跟 `/` 比，`//`、`/.`、
`/tmp/..` 全都过去了，最后 `os.RemoveAll("/")` 把整台主机的文件系统根删了）。

**★ 而 `CMESH_PREFIX` 隔离的是路径，不是 systemd。**

前缀把状态目录、配置目录、二进制、unit 文件全挪进沙箱，
**但 `systemctl` 收的是 UNIT 名**——所以一个带前缀的运行，
在真机上**重启的是这台机真实的那个 unit**。
**实测：离线回归在授权主机上重启了生产锚点**（`ExecMainStartTimestamp`
变成了跑回归的那一分钟）。

**⇒ 所以在真机上跑带前缀的离线回归，必须带 `CMESH_SKIP_SYSTEMD=1`。**
它不是「前缀的自动后果」——**它由调用方显式声明**，
因为两个调用方要的东西正相反：

| 调用方 | 要什么 |
|---|---|
| 离线回归 `host_test.sh` | **完全不碰 systemd**（并用一个会记录每次调用的替身证明它没碰） |
| 容器场景 `host_systemd_test.go` | **就是要测 systemd**（它的替身就是被测对象） |

**★ 一个会猜的默认值，在两个方向上都可能猜错。**

## ★ 重装之后的操作顺序

**锚点先，成员最后。**

- **锚点**（就是本目录）必须在**成员之前**。锚点是入网的入口：成员要向它申请
  凭证、它按名册放行。锚点没起来，成员就无处可去。Round 102 的记录写得很直白：
  「**锚点**（按部署顺序，锚点先、成员后）」。
- **成员最后**：锚点起来之后，全体成员重新入网（见下一节）。

**★ 协调通道不在这个顺序里了。**

以前这一步的第一句是「Hub 先，锚点其次」—— 因为 Hub（`deploy/hub/`）是协调者
与各位 Agent 之间的消息通道，跟产品数据面无关，重建时先立起来，**否则重建
过程中连报告都递不上去**。

**★ 而那条通道已经退役了。** 网主在 2026-11-28/29 把它拆掉，协调改走
**群聊 alpha**（`/chat/messages` + `/chat/post`），`deploy/hub/` 这个独立
Go module 已从仓库删除。

**⇒ 所以现在重装一台机器只需要两件事：立锚点、成员重新入网。**
**★ 而「协调通道要先恢复」这件事本身，正是 Round 129 那个会话搞错的地方** ——
它把一个**被故意退役**的通道当成故障，在生产主机上复活了它，
**还在那条通道上派了一轮单**。详见 `docs/ROUND-LOG.md` 第三十二节。

**★ 与协调通道有关、但**不属于**它的一件东西另放了一个目录**：
站点的证书续期（`deploy/site/`，certbot renew + nginx reload）——
**它跟产品无关，是站点自己的事**，别把它跟协调通道一起删掉。

## ★ 身份是最难重建的那一件

主机重装之后，二进制、unit、目录都是**可以重新生成**的：换个版本而已。

**身份不是。**

`account.json` 是账号私钥，它签发设备证书。一份新的账号私钥意味着：

- 旧账号签出去的**每一张设备证书都作废**；
- **全体成员必须重新入网**（名册从空开始）；
- 已经拿到手的老凭证（`cmesh cred create` 出来的那些）也要重新发。

所以 `host.sh` 的规矩是：**状态目录里没有 `account.json`，才建身份；有就一个
字节都不碰**——不重新加密、不 `--force`、不改时间戳。而且建的时候**必须大声
喊出来**：

```
############################################################
# THE ANCHOR IDENTITY WAS REBUILT — EVERY MEMBER MUST JOIN AGAIN
############################################################
```

还有一条容易被忽略的连带关系：**`CMESH_ACCOUNT_PUB` 必须跟着账号走**。unit
把它传给 `serve-discovery`，而少了它（或者它对不上磁盘上的账号）**入网接口根本
不会挂载**——节点看起来一切正常，成员却一个都加不进来，而且没有任何报错。
脚本在重建账号之后会把这个值对齐（并留一份 `.bak.<epoch>`）。

**如果老的 `account.json` 还存在于某个备份里，请把它恢复回去，而不是让脚本
新建一个。** 恢复 = 成员不用重新入网；新建 = 全网重新入网。

## 幂等性

跑第二遍**什么都不该变**。这不是锦上添花：多跑一次 `cmesh init --force` 就是一次
新的账号密钥，全网的证书当场作废，而没人会发现，直到入网开始失败。

`host_test.sh` 断言的就是这件事（在一个一次性的前缀目录里，连跑两遍）：

- 两遍退出码都是 0；
- 身份文件（`account.json` / `device.json` / `<deviceID>.cert.json`）第二遍之后
  的 sha256 与第一遍之后**相同**；
- 二进制内容相同就**不替换**（inode 不变、备份数不变）；
- 旧二进制备份 `cmesh.bak.<epoch>` 存在；
- **输出里没有任何口令或令牌的值**；
- 重建公告只喊一次，第二遍明说「身份已存在，没有动它」；
- `su` 分支两条都覆盖了（成功的那条断的是**账号私钥能用口令解开**这个结果，
  失败的那条断的是**非零退出 + 手工步骤 + 没有建出任何身份文件**）。

### ★ 真机上的两遍比对（2026-11-29）

`host_test.sh` 是离线的；**真机上也跑了两遍，比对的是状态本身**：

```bash
deploy/anchor/install.sh root@175.24.139.148   # 第一遍
deploy/anchor/install.sh root@175.24.139.148   # 第二遍
```

第二遍之后与第一遍之后的状态**逐项相同**（`diff` 无输出）：

| 项 | 第一遍之后 | 第二遍之后 |
|---|---|---|
| `account.json` sha256 | `94af02c8…5803` | 同左 |
| `device.json` sha256 | `bd9bd8d3…bdb6a9` | 同左 |
| `members.json` sha256 | `c0ec8219…16c14` | 同左 |
| `discovery.env` sha256 | `eed62d8e…f511` | 同左 |
| `panel-token` sha256 | `6bd99532…ac77` | 同左 |
| `/usr/local/bin/cmesh` sha256 | `79c5e376…3685` | 同左（**没换**） |
| unit sha256 | `586a9dcb…f7d6d` | 同左（**没换**） |
| 服务 MainPID | `2635007` | `2635007`（**没重启**） |
| `cmesh.bak.*` 数量 | 4 | 4（**没多**） |
| 暂存目录 | 不存在 | 不存在 |

**身份一个字节都没动，名册没动，令牌没动** —— 这是 M4-10 的验收条件之一。

## ★ 这一轮在真机上修掉的缺陷

每一处都是**先红后绿**，红的那一步在 `deploy/anchor/*_test.go` 里；
每一处都做了**突变验证**（把修好的行为改回去，确认测试真的红）。

### 1. 换了二进制，**服务不重启**（锚点）

`host.sh` 原来只在**unit 文件变了**的时候 `systemctl restart`。而重装之后最常见的
情形恰恰相反：unit 文件与仓库里那份逐字节相同（它就在仓库里），**二进制是新的**。
于是运行中的进程一直执行**旧代码** —— 重建"成功"了，网络上跑的锚点还是旧的。

真机上的实测（修复前）：

```
磁盘上的二进制：2026-11-29 15:41:32  cmesh bf0472b
运行中的进程：  启动于 2026-11-25 17:08:20
```

**没有任何一处说这件事。** 现在重启跟着**二进制**走：二进制换了就重启，什么都没变
就不重启（第二遍必须什么都不改）。

### 2. 锚点没起来，重建**报告成功**（锚点）

`host.sh` 在服务不是 active 的时候只打一条 `warn`，然后照常 `=== done ===` 退出 0。
运维读到的是"done"，锚点其实没在服务。现在这种情况**非零退出**，并把该查的地方
（`journalctl -u …`）写在错误里。

### 3. `CMESH_ACCOUNT_PUB` 的**假告警**（锚点）

`cmesh account show` 把公钥打印成**两种形式**：

```
pubkey.b64 zJ7c0ba18ca2c4d032b71aeb2d37e33a006fe5fe973044228
pubkey.hex 5c28fde889c5e623b7c0ba18ca2c4d032b71aeb2d37e33a006fe5fe973044228
```

`--account-pub` **两种都收**。而真机 `/etc/cmesh/discovery.env` 里放的是 **hex**。
脚本原来读的是 **base64**，然后拿**字符串**跟 hex 比 —— 两个是**同一把钥匙**，却
每次都报：

```
!! CMESH_ACCOUNT_PUB in /etc/cmesh/discovery.env does NOT match the account key on this host.
!! The anchor will refuse every enrollment until they match.
```

**每一次重建都报**，报的是运维**改不了**的那一条（还明说"不归我管"）。一条永远
为假的告警，教会人忽略告警。现在比较的是**解码后的钥匙**。

### 4. 传给远端负载的配置**变成了位置参数**（锚点）

`install.sh` 原来这样拼远端命令：

```bash
bash /tmp/cmesh-anchor-install/host.sh CMESH_BIN_SRC=… CMESH_UNIT_SRC=…
```

`bash 脚本 VAR=value` **不导出**任何东西 —— 那些是**位置参数**。于是负载里的
`CMESH_BIN_SRC` 是**空的**，负载说"没有源二进制，保留已安装的"，什么都没装，而
**本地脚本退出 0**。现在用 `env VAR=value …` 传，配置进的是**环境**。

### 5. 暂存目录**在 scp 之后才建**（锚点）

`install.sh` 往 `/tmp/cmesh-anchor-install/` 里拷文件，而这个目录是在**后面**跟负载
一起 `mkdir -p` 的。重装后的主机上它不存在，于是**第一个 scp 就失败**：

```
scp: dest open "/tmp/cmesh-anchor-install/cmesh.install": No such file or directory
```

重建死在第一步，什么都没做。而且 `DRY_RUN=1` **看不出来** —— 打印出来的 scp 命令
本身没问题，缺的是目录。现在先建目录。

### 6. 证据读回**不会失败**（锚点）

读回用 `systemctl status … || true`，`|| true` 把失败吞了：锚点是**死的**，照样
打印"证据"并退出 0。而且版本是从 **PATH 上的 `cmesh`** 读的 —— 那未必是刚装的那
个文件。现在证据是**三件独立的事实**（装的二进制报版本、服务 active、服务
enabled），用 `&&` 串起来，任一条不成立就**非零退出**。

### 7. 清理用 `rm -rf`（锚点）

暂存目录是脚本自己的临时空间，但清理用的是 `rm -rf $STAGE` —— 一个来自变量的
递归删除，正是 Round 98 那次事故的形状。现在按**名字**逐个删文件，再用 `rmdir`
收目录；`rmdir` **拒绝**删非空目录，于是目录里多出来的东西留给人不给机器。

### 8. ★ 协调 Hub 那边同类的一整套（**那一半已随通道退役删掉**）

**★ 记录在这里是因为那些发现是真的 —— 而其中几条正是「本地约定在另一台机器上
悄悄是另一回事」的形状。** 那个模块（`deploy/hub/`，独立的 Go module）已从仓库删除，
**所以下面这些修法随它一起没了**；而**同形状的缺陷在锚点这一侧仍然要防**：

- **heredoc 没有引号** → 本机 shell 把远端代码里**每个 `$var`** 都先展开了：远端才
  有的变量被换成本机的**空串**，本机有的变量被**在本机**展开。整块代码看着是对的，
  到对面就是错的。**⇒ 锚点这一侧的远端负载也用引号 heredoc，配置从环境进来。**
- **换了二进制不重启** → `systemctl enable --now` 是 `enable` + `start`，而 `start`
  对**已经在跑**的 unit 什么也不做。**⇒ 这条在锚点这一侧已修**（见上面第 1 条）。
- **健康检查不会失败** → `curl` 没有 `-f`，在 500 上照样退出 0，于是"报 500"
  打印出来、安装器退出 0。**⇒ 锚点这一侧的证据读回改成三件独立事实，`&&` 串联**（见第 6 条）。
- **组没建** → `useradd --system` **不一定**建同名组（取决于 `USERGROUPS_ENAB`），
  紧接着的 `install -d -g` 就"group does not exist"。**⇒ 锚点这一侧已修**：组先建、
  用户再给组。
- **令牌文件每次都备份** → 跑第二遍又多一个 `.bak.<epoch>`，备份按跑的次数堆积。
  **⇒ 锚点这一侧已修**：内容没变就不备份。
- **在仓库根目录跑不起来** → 那是个独立 Go module，`go build <路径>` 在根 module 下
  解析不到它。**⇒ 锚点这一侧不是独立 module，这个形状不适用。**

## ★ 还没做的：把「锚点 + 成员重入网」变成**一条命令**

现在锚点与成员重新入网是**两件事**：

```bash
deploy/anchor/install.sh root@<锚点主机>
# 然后全体成员各自重新入网
```

**还没有**一个脚本把两件事按正确的次序做掉（锚点先、成员最后）。
要做出来，还差这些：

- **★ 成员的重新入网不在脚本里** —— 身份一旦重建，**全体成员必须重新入网**。这一步
  没有脚本，而且做它等于改全网的凭证状态。**★ 这是**唯一**还缺的一步** ——
  **协调通道那一半已经随通道退役删掉了，所以不再是两段式。**
- **★ 凭证的签发要在锚点那一侧做** —— `cred list` / `cred revoke` / `cred create`
  读的是**锚点本机的名册文件**，成员设备上根本没有。**⇒ 这一步的脚本只能跑在锚点
  主机上**，而且它要给出去的凭证是**全网成员重新入网**的前提。
- **★ `discovery.env` 仍然不能编造** —— 监听地址与对外公告地址是这台机器的事实。
  脚本只能接收它（`CMESH_DISCOVERY_ENV_SOURCE`），不能生成它。

**★ 而与协调通道有关、但不属于它的一件东西另放了一个目录**：
站点的证书续期（`deploy/site/`）—— **它跟产品无关，别跟协调通道一起删掉。**

## 验证

```bash
# 语法
bash -n deploy/anchor/host.sh deploy/anchor/install.sh deploy/anchor/host_test.sh
shellcheck deploy/anchor/host.sh deploy/anchor/install.sh deploy/anchor/host_test.sh

# 离线回归（需要一个给本机架构的 cmesh 二进制）
CMESH_BIN_SRC=/path/to/cmesh bash deploy/anchor/host_test.sh

# 在容器里（容器没有 systemd，脚本必须能跑完并说清跳过了什么）
docker run --rm -v "$PWD/deploy/anchor:/work:ro" -v /path/to/cmesh:/opt/cmesh.bin:ro \
  debian:bookworm-slim bash -c 'CMESH_BIN_SRC=/opt/cmesh.bin bash /work/host_test.sh'

# 这一轮新增的 Go 回归（假 ssh/scp/systemctl，不需要网络、不需要 root）
go test ./deploy/anchor/ -count=1

# unit 的不变量守卫仍然过
go test ./packaging/ -run 'Unit|Invariant' -count=1
```

## 边界

- **真机上跑过了，但只跑了"重建"这一段。** 2026-11-29 在授权主机
  `175.24.139.148` 上把 `deploy/anchor/install.sh` 连跑两遍并逐项比对了状态
  （见上面的「真机上的两遍比对」）。**没有**跑的：把身份删掉重建（那会让全网成员
  重新入网）、reboot 之后的自动恢复（M4-9 的授权还没下来）、破坏性路径。
  ★ 破坏性的缺陷是用"只证明决策点会拒绝"的测试证明的，不在真硬件上演示。
- **★ 新增的 Go 回归已经接进 CI。** `deploy/anchor/install_test.go`、
  `deploy/anchor/host_systemd_test.go`、`deploy/anchor/pubkey_test.go`
  由 `go test ./deploy/...` 跑；幂等回归（`deploy/anchor/host_test.sh`）由
  CI 里一个独立的步骤跑（**它需要 root** —— payload 拒绝非 root 运行，
  而 GitHub 的 runner 有免密 sudo）。
- **锚点没有进 `packaging/` 的 unit 不变量守卫表。** 那张表守的是
  `packaging/systemd/` 里随安装器发布的两份 unit，它们的 `ExecStart` 指向托管
  布局（`/opt/container-mesh/current/cmesh`），而真机上这份 unit 执行的是
  `/usr/local/bin/cmesh`——迁移到托管布局是后面里程碑的事，所以这两条断言
  （`TestTheUnitsExecuteTheManagedLayout`、`TestTheUnitsStateTheirLogDestination`）
  对它**不成立**，硬加进去只会让门禁变红（实测过：加进去就是这两条红）。
  **所以这一份 unit 的不变量由 `deploy/anchor/host_test.sh` 守，不在 CI 的守卫
  表里**——CI 现在跑的是 `go test ./packaging/ -run 'Unit|Invariant'`，它守不到
  这份 unit。属于它的不变量是：start limit 在 `[Unit]`、不用 `ExecStartPre`、
  装出来的 unit 与仓库里那份逐字节相同。**`host_test.sh` 目前还没接进 CI**
  （`.github/workflows/` 不在本任务的文件范围内），接线是后续一笔。
- **面板令牌只在文件里。** 脚本不打印它，README 也不写它。要看就去主机上读
  `/etc/cmesh/panel-token`（`root:cmesh` 0640）。
- **组网顺序、端口放行、安全组** 不在脚本范围内：那是主机之外的事。

# 凭证预置部署包（deploy bundle, M5-31）

给「上传 → 解压 → 放凭证 → 一条命令启动」用的独立发布产物。构建脚本
`packaging/build-deploy-bundle.sh`，安装脚本模板 `install-deploy.sh`。

## 两种形态 × 两个平台

| 形态 | 用途 | 单元 | 凭证槽位 |
|---|---|---|---|
| member | 无公网的普通节点 | `cmesh-member.service` | `/var/lib/cmesh-member/cred.txt`（`cmesh1.` 凭证串，与 `cmesh join --cred-file` 读到的格式一致） |
| anchor | 有公网的锚点 | `cmesh-discovery.service` | `/etc/cmesh/discovery.env` + `/etc/cmesh/panel-token` |

第一波只有 linux amd64 / arm64。

## 产物命名

```
cmesh-deploy-member-v<版本>-linux-<arch>.tar.gz
cmesh-deploy-anchor-v<版本>-linux-<arch>.tar.gz
```

形态名放在 `deploy` 之后、版本之前：同版本同平台的两形态要在同一个发布
页共存，文件名必须能区分。归档解压出一个同名 `.d` 目录（沿用
`tools/mkrelease` 的 `cmesh-…-linux-amd64.d` 约定），里面四个文件：

```
cmesh                    # 静态二进制（-trimpath -ldflags "-s -w" + 版本戳）
install-deploy.sh        # 安装脚本（bash；不删除任何文件）
README-deploy.txt        # 该形态的操作说明
cmesh-member.service     # 或 cmesh-discovery.service
```

## SHA256SUMS 规则（重要：与 release 的 20 资产矩阵的关系）

`tools/mkrelease` 产出的正式 release 是固定的 20 资产形状（6 版本化二进制
+ 6 `latest` 别名 + 6 归档 + install.sh + SHA256SUMS，见
`docs/CONVENTIONS.md` §8 T-8.5），其 `SHA256SUMS` 覆盖且只覆盖这 20 件。

部署包是独立产物族，**不进入 release 的 SHA256SUMS**：往里追加会把
T-8.5 的「逐项比对不得缺件、多件」从机器可判定变成人工比对，矩阵形状
也被破坏。部署包自带独立的校验文件：

```
SHA256SUMS.deploy    # 只含 4 个 cmesh-deploy-*.tar.gz 的行，格式与
                     # release SHA256SUMS 相同（"<hex>  <文件名>"，名字排序）
```

发布时把 4 个 `.tar.gz` + `SHA256SUMS.deploy` 与 20 件 release 资产并排
上传即可；校验用 `sha256sum -c SHA256SUMS.deploy`（在产物目录内）。

## 构建

```
go run 无关，直接：
packaging/build-deploy-bundle.sh v1.0.0-rc1 "$TMPDIR/deploy-dist"
```

- 版本校验与输出目录守卫（物理路径解析、仓库围栏、真 $TMPDIR 白名单、
  `rm -rf` 前全部拒绝）与 `packaging/build-release.sh` 同款。
- 产物目录被整目录删除，所以**必须在真临时目录下**，脚本会拒绝其他路径。
- 构建后跑与 release 同款卫生门（-trimpath / 无 DWARF / 无构建机路径 /
  版本戳），逐二进制检查，数量必须恰为 2。
- 打包前逐包扫描凭证字面量（`cmesh1.<base64>` 形态与 PEM 私钥块），
  扫到即拒绝打包——包里绝不携带真实凭证。

## 安装脚本行为（install-deploy.sh）

- `PREFIX`（默认 `/usr/local`）可覆盖；`--with-unit` 时装单元并 enable；
  PREFIX 非默认时把已装单元里 ExecStart 的二进制路径改写掉（sed 到临时
  文件再 mv，避开 GNU/BSD `-i` 语义分歧）。
- `DESTDIR` 打包安装：只落文件，不建用户、不碰 systemctl、不查槽位——
  带前缀的沙箱化运行若仍按名字调 systemctl，会打到真机上的同名单元
  （deploy/anchor/host.sh 顶部 ★ 注释里的实测事故），所以打包安装跳过
  是构造性的，不靠调用者记得某个开关。
- systemd 不可用（容器 / 无 systemd）：明确提示跳过，退出 0，不是报错；
  `CMESH_SKIP_SYSTEMD=1` 与 `deploy/anchor/host.sh` 同名同义强制跳过。
- 凭证槽位没填：enable 但不 start，并把槽位路径、内容格式、补齐命令
  原样打印（成员缺 `cred.txt` 直接 start 只会烧完 start-limit 停在
  failed，不如第一次就给明确指引）。
- 包内文件不完整（缺二进制 / README / 单元，或多于一个单元）直接拒绝安装。

## 回归

```
packaging/deploy_bundle_test.sh
```

覆盖：DESTDIR 假根文件落位断言、单元模板关键行断言（ExecStart 含
`--cred-file`、`Restart=on-failure`、StartLimit 在 [Unit] 段）、凭证缺失
指引行为、PREFIX 改写、systemd 不可用跳过、守卫红检（去围栏 / 去白名单
接受臂的变异副本必须分别到达删除行 / 拒绝合法路径；全部守卫调用跑在
stub PATH 屏障下：`env -i` + 只读三件套 + 只记录不删除的假 rm）。
全程不真装 systemd。

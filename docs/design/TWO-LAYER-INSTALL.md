# 两层安装设计 · CLI 层 + 可选 Web 层（TWO-LAYER-INSTALL）

> 状态：设计稿（网主 2026-12-08 拍板形态），对应 `develop@2009e80`。
> **落地进度（2026-12-10 核对 develop tip）：§① 二进制侧已落地**——`//go:embed`
> 全部拆除、`relay.Config.WebRoot` + 按请求 `os.OpenRoot`、`serve-discovery --web-root`
> 与缺失时 404 JSON 都已上线；**§②–§④（打包资产、安装器、systemd 联动）尚未开工**，
> 本文余下部分仍是设计，安装器旗标在现网不存在。当前装 Web 层的途径：
> `--web-root` 旗标 / `CMESH_WEB_ROOT` 环境变量 / 可执行文件旁 `web/` 目录。
> 落实原则：PLAN §10 **PM-1**（界面是可选展示层，核心二进制不含前端资源；第三方界面只依赖带版本号的 /api/mesh 契约）与 **PM-R2**（诚实行为，缺失不伪造）。
> 登录门（2026-12-21 随 rc7 批落库）：`serve-discovery --panel-password-file` 挂载 POST /api/login、/api/logout；/api/mesh、/api/probe 同时认会话 cookie 与 X-Panel-Token——浏览器登录与脚本/监控（X-Panel-Token）两条通道并存；未配密码时登录路由不存在、原令牌流逐字节不变。
> 已拍板形态：**第一类 = 纯 CLI 层安装（默认）**；**第二类 = 可选 Web 层加装**；可单装 CLI、可齐装 CLI+Web、可在已装 CLI 上后装 Web；**禁止脱离 CLI 单独安装 Web**（它伺服的是锚点的 /api/mesh）。

## 0. 现状盘点（@2009e80 核实）

| 组件 | 现状 |
|---|---|
| 驾驶舱内嵌 | internal/relay/assets.go `//go:embed all:cockpit-dist`（约 1.0 MB 静态产物，缺失回 500）；该压缩 JS 同时制造静态扫描 11/14 条误报（§69①） |
| 轻量面板 | internal/relay/panel.go `//go:embed panel.html`（19 KB）伺服 /panel-lite；/api/mesh 走 X-Panel-Token |
| 阶段 1 中继看板 | internal/relay/status.go 内联 dashboardHTML 伺服 /dashboard（配对中继运维页，**非组网面板**，本轮不动） |
| 锚点 CLI | runServeDiscovery 有 --panel/--panel-token(-file)，无 --web-root |
| 发布组装 | 6 平台二进制 + 6 latest 别名 + 6 tar.gz + install.sh + SHA256SUMS = 20 资产/19 行（恒等式：行数 = 资产数 - 1，F9 已修正口径） |

## ① 二进制侧

1. **拆除全部面板内嵌**：删 internal/relay/cockpit-dist/ 与 assets.go 的 embed；panel.html（/panel-lite）迁 web/public/panel-lite.html。internal/relay 零 //go:embed，严格 PM-1。
2. **/dashboard 边界**：status.go 的阶段 1 中继看板（8 KB 内联）本轮不动（避免连带 build-demo.sh）；是否一并剥离开工前拍板。
3. **relay.Config 加 WebRoot**（空 = 未配置）；Server 加 webRoot + SetWebRoot；**按请求 os.OpenRoot**（go 1.24）：
   - OS 层禁 `..` 穿越与 symlink 逃逸；
   - webRoot 允许是 symlink（如 current/web）⇒ 先装 CLI 后补 Web **无需重启锚点**即时生效；
   - 防御：拒目录条目、单文件 ≤16 MiB、fs.ValidPath 清洗。
4. **serve-discovery 加 --web-root**（已落地），优先级：旗标 > `CMESH_WEB_ROOT` 环境变量 > 默认 `<exe-dir>/web` 自动探测（EvalSymlinks；托管布局下自动命中同版本 `versions/<v>/web`）。**缺失不阻断启动**，stderr 诚实打印两态之一（有 index.html → panel URL + web root；无 → 「Web UI not installed … /panel returns 404」+ 一句安装提示 + API URL；该提示当前指向的安装器旗标尚未实现，见文件头状态）；EACCES 打真实权限错误，不伪装「未安装」。

### 无 Web 层时 /panel 行为（PM-R2）

| 场景 | 行为 |
|---|---|
| 未传 --panel | 404（未挂载，现状） |
| --panel + 无 Web 层 | /panel、/panel/、/panel-lite、/panel/* ⇒ **404 + JSON**（`error=web_ui_not_installed`、附安装提示；**不含宿主机路径**，守 R-2.4；不发 308）；/api/mesh **完全不受影响**（401/200 照常） |
| --panel + 有 Web 层 | /panel → 308 → /panel/ → 200（CSP/MIME/no-store 现状保持）；缺失资产 404 不回 index.html；未知子路径 SPA 回退 |
| index.html 存在但不可读 | 500 + `web_ui_unreadable` + stderr 真错误（不掩盖成未安装） |

### 向后兼容：**不保留内嵌后备、不引入 -tags embedweb**

理由：① PM-1 红线（docs/PLAN.md:441 定为不再讨论的产品边界）；② D79 教训否决 build-tag 双轨休眠代码；③ 诚实 404 + `--web-only`（设计，未实现）原地补装零成本；④ 需要面板的锚点升级时直接带上 Web 层加装旗标（§③ 设计，未实现），`current` 原子切换零空白窗。
升级文档（rc4 Release Notes/README/packaging+deploy README）：纯成员机按原命令升级（二进制瘦身 ~1 MB 零动作）；`--panel` 锚点升级追加 Web 层加装旗标（未实现前用 `--web-root` 指向磁盘 Web 层）；已纯 CLI 升级导致 404 的，补上 Web 层即刻恢复；/var/lib/cmesh 身份与令牌逐字节保留。

## ② Web 层资产与 SHA256SUMS

- 构建：`cd web && npm ci && npm run build` → web/dist（index.html、panel-lite.html、assets/js+css）。
- 资产：`cmesh-web-<version>.tar.gz`（约 300 KB gzip）+ `cmesh-web-latest.tar.gz`（推荐发，与二进制 latest 别名对称；`VERSION=latest` 路径的安装器依赖固定字面量）。
- tar 规范：统一 `web/` 前缀、全 TypeReg、排序、0644/0755、无 symlink 无 `..` 无绝对路径、免 `--strip-components`（兼容 BusyBox）。
- mkrelease 加必填 `--web-dir`（缺则拒绝产出半成品）；build-release.sh 加 `CMESH_WEB_DIST`（未设则 npm 构建置于 `rm -rf "$OUT_ABS"` **之后**，脚本不引入重定向/PATH=/绝对路径命令——静态审计兼容）。
- **守卫联动**：mkrelease main_test 7→9 行期望 + latest 别名断言 + 6 处 assemble 适配 + manifest 公式（`行数==资产-1`）不变自动覆盖 + 新变异（漏写 cmesh-web-* ⇒ 必红）；**rc4 发布验收 = 22 资产 / 21 行**（历史 rc2 的 20/19 不改）。

## ③ 安装器（双安装器同语义）

| 场景 | 行为 |
|---|---|
| 默认 | 仅装 CLI；不建 web/ |
| 加装 Web 层旗标（未实现，命名见 §③ 设计）/ CMESH_WITH_WEB=1 | CLI+Web 双摘要校验 → 同一 stage 原子提交 → current 切换 |
| --web-only（已装 CLI） | 只补同版本 web/；`CMESH_VERSION=latest` 时自动沿用 current 所指版本 |
| --web-only 无 CLI | **拒绝 rc=1**：零网络请求、不建安装根、不留半成品 |
| 互斥/非法组合 | rc=2 用法错误 |
| --rollback | 四道门（点串/根标记/摘要/地板）不变，两层随同一符号链接回滚；目标版本无 web/ 时允许并明示 `/panel will return 404` |
| --uninstall [--purge] | 两层一起清；保留 $STATE_DIR；purge 走既有防误删守卫 |

布局：`versions/<v>/cmesh + cmesh.sha256 + web/{index,panel-lite,LICENSE,assets/} + web.sha256`；**版本锁步**（web/ 在版本目录内，current/cmesh 与 current/web 永不同版漂移）；不新增顶层 web 链接（统一经 current/web）；**权限不变量**（umask 077 下显式 0755/0644，防 systemd 非特权用户读不了——F3 同类缺陷预防）；安全解包（Go：纯标准库 tar，仅 TypeReg/Dir、强制 web/ 前缀、≤64 MiB、≤512 文件；Shell：tar -tzf 预检 + stage 断言零 symlink + index.html 常规文件，过检才原子提交）；install.sh 的 CMESH_VERSION 同步补点串拒绝（与 rollback/Git 侧 safeVersion 对齐）。

## ④ systemd

- discovery unit ExecStart 追加 `--web-root /opt/container-mesh/current/web`（写死托管路径：unit 已写死 current/cmesh 被 TestTheUnitsExecuteTheManagedLayout 钉住；老 .env 无 CMESH_WEB_ROOT 时 255 下未定义变量展开为空参数——写死保证老 env 零修改升级）。
- **不为 web/ 加 ExecCondition**：纯 CLI 安装下 unit 必须 active（NRestarts=0），组网/中转/凭证//api/mesh 全正常，仅 /panel 404 JSON。
- 沙箱（ProtectSystem=strict + ReadWritePaths=/var/lib/cmesh）对 current/web 天然只读，无需放宽。
- member unit 不动；deploy/anchor 旧 unit（/usr/local/bin）本轮选择待 M5-20 统一时一并处理，文档明示差异。
- **回滚地板联动（必改 4 处）**：CMESH_UNIT_FLAGS 追加 `serve-discovery:web-root`；cmesh-install unitDriverFlags 同步；两处 rollback_test 的 flagsServingTheUnits 加 web-root；mutation_test 的 CMESH_UNIT_FLAGS 与 ExecStart 变异原文同步。

## ⑤ 测试计划（五组，红→绿+变异）

1. **安装器两层用例**：单装 CLI（无 web/、不请求 web 包）；齐装（umask 077 下 0755/0644 断言）；已装 CLI 后 --web-only（原子落盘、跟随 current 版本）；**只装 Web 拒绝**（rc=1、零请求零残留）；互斥拒绝（rc=2）；篡改与恶意 tar 拒绝（../、/abs、symlink ⇒ 双层均不落盘）；两层回滚（含纯 CLI 版本回滚的 web/ 消失明示）；卸载/purge。
2. **/panel 行为守卫**：无 Web 404+JSON（变异：改 308/500/去提示 ⇒ 红）；有 Web 308→200 链（保留 D1 契约与测试名）；路径穿越/symlink 逃逸拒绝（变异：退回裸 filepath.Join ⇒ 红）；**TestCockpitDynamicWebRootFollowsLateInstall**（运行期落盘 index.html ⇒ 404 立即变 200，无须重启；变异：启动期缓存失败状态 ⇒ 红）；**TestCoreBinaryEmbedsNoFrontendAssets**（PM-1 守卫：编译产物扫 panel 标题/黑名单 0 命中；变异：加回 embed ⇒ 红）；既有 D3/D4/D6 bundle 守卫改读 web/dist（CI 置 CMESH_REQUIRE_WEB_DIST=1，本地未构建显式 skip 指路）。
3. **mkrelease 守卫**：9 行期望 + web 别名逐字节一致 + 拒绝无 webDir/缺 index.html + tar 可移植性 + 清单漏写变异。
4. **build_release_test.sh**：新增拒删 web/ 与 web/dist/ 用例；CMESH_WEB_DIST 无效时在 rm -rf 前退出 rc=2；既有 15+ 拒绝与 NOGUARD/WALL 双变异维持。
5. **systemd/CI**：TestDiscoveryUnitPassesManagedWebRoot；真实 systemd 容器「无 web/ active + /api/mesh 200 + /panel 404 JSON → 落盘 web/ → 308→200」；CI 加 Node 22 构建 + CMESH_REQUIRE_WEB_DIST=1；本地门禁含 CMESH_MUTATION_CHECK=1 与 check --strict-mutation + selfcheck。

## ⑥ rc4 发布资产清单（22 资产 / SHA256SUMS 21 行）

6 版本化二进制（纯 CLI，每份瘦身 ~1 MB）+ 6 latest 别名 + 6 平台 tar.gz + **cmesh-web-v1.0.0-rc4.tar.gz（新增）** + **cmesh-web-latest.tar.gz（新增）** + install.sh + SHA256SUMS。恒等式 `行数 == 资产 - 1` 保持。逐项清单见实施时的 SHA256SUMS 字典序。若网主裁定不发 web-latest 别名：21 资产/20 行，代价是安装器 latest 路径需反查文件名（POSIX sh 易脆弱，不推荐）。

## ⑦ 工作量与批次（合计 4–6 轮）

| 批次 | 内容 | 轮次 |
|---|---|---|
| 1 | 二进制侧（去 embed、OpenRoot、404 JSON、--web-root、守卫重构） | 1–1.5 |
| 2 | mkrelease --web-dir + 打包 + 守卫（7→9 行）+ 变异；build-release.sh 与静态审计兼容 | 1 |
| 3 | 双安装器两层闭环（两层加装/补装旗标、安全解包/权限/回滚/卸载）+ 两套单测 + mutation 表 | 1.5–2 |
| 4 | systemd + 地板四处联动 + CI Node 构建 + 文档 + decisions 记 D + 授权主机两层实测 | 1–1.5 |

## ⑧ 风险与缓解

| # | 风险 | 级别 | 缓解 |
|---|---|---|---|
| R1 | 既有锚点按旧习惯升级后 /panel 404 被误判故障 | 高 | 404 JSON 直写恢复命令；Release Notes 置顶两层升级表 |
| R2 | mutation/strict-mutation 联动断裂（UNIT_FLAGS/ExecStart 字面匹配、D1/D3/D4 指针） | 高 | 测试函数名保留；同笔提交同步 mutation 表；每批跑 CMESH_MUTATION_CHECK=1 + check --strict-mutation + selfcheck |
| R3 | CI 需 Node 构建 web/dist；纯 Go 离线找不到 dist | 中 | setup-node+npm cache+CMESH_REQUIRE_WEB_DIST=1；伺服层单测用临时夹具不依赖 dist；bundle 审计无 dist 时显式 skip 指路 |
| R4 | BusyBox tar 兼容 + umask 077 权限（F3 同类） | 中 | web/ 前缀免 strip；tar -tzf 预检；显式 chmod；umask 077 钉死 |
| R5 | build-release.sh 触发静态 awk 审计 | 中 | npm 构建置于 rm -rf 后；零重定向/PATH=/绝对路径；补拒删用例 |
| R6 | --web-root 抬升回滚地板到 rc4（不可回 rc1-3） | 低-中 | 预期行为写入 README；新二进制默认探测 exe-dir/web 可平滑过渡 |

## ⑨ 开工前待网主确认两点

1. panel.html（/panel-lite）迁入 Web 层、/dashboard（阶段 1 中继看板）暂留——本稿推荐，确认？
2. 是否随 cmesh-web-<v>.tar.gz 同发 cmesh-web-latest.tar.gz 别名——本稿推荐发，确认？

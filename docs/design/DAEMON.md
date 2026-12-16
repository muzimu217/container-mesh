# 守护与持久化（DAEMON）· 设计草案 v0.1

> 状态：候选（登记不排期，待网主排入 M6+）。背景：容器/沙箱环境进程不跨命令存活，
> 节点掉线后需人工重启；持久目录保文件不保进程。

## 一、问题定义

- **环境 A · 常驻主机/NAS**：进程天然常驻，重启后需要自拉起 → 需要「自启动」
- **环境 B · 一次性容器**（CI、沙箱、计费容器）：进程树随命令结束被回收 → 需要「守护拉起」与「状态持久化」
- **环境 C · 有托管层的平台**（systemd / supervisord / k8s / 平台 entrypoint 注入）→ 只需提供标准配置文件

## 二、设计要点（可选开关，默认关闭）

1. **`--daemon` 守护模式（可选开关）**
   - `cmesh serve-discovery --daemon`：fork 后脱离终端，pidfile 记录 PID（如 `state/cmesh.pid`）
   - 启动前检查 pidfile：已有活进程则拒绝重复实例（防双节点同身份抢注）
   - `--daemon-stop`：读 pidfile 发 TERM，优雅下线（先向 discovery 发离线通告再退）
2. **看门狗（轻量，不引重依赖）**
   - `cmesh watchdog --exec "serve-discovery ..."`：子进程退出即指数退避重启（1s/2s/4s…上限 60s），日志滚动到单文件
   - 适用于环境 B：一条长命令里 `watchdog` 包住节点，命令期内自愈崩溃
3. **状态持久化（已有基础，补齐清单）**
   - 已有：`state/device.json`（设备身份）、`state/discovery.json`（网络配置）
   - 补充：崩溃时的 `state/last-run.log`（最后 N 行环形日志），便于拉起后自诊断
4. **标准托管配置随包分发**
   - `contrib/systemd/cmesh-node.service`（Restart=always，参考已有模板）
   - `contrib/supervisord/cmesh-node.conf`（autorestart=true）
   - `contrib/entrypoint.sh`：容器镜像入口示例（`exec cmesh watchdog --exec ...`）
   - 文档各给三行安装说明，覆盖环境 A/C
5. **可选开关原则**
   - 默认行为不变（前台运行，Ctrl-C 退出）；`--daemon`/`watchdog`/托管配置全部 opt-in
   - 不做：不内置 cron、不依赖 systemd 存在性探测、不做远程守护协议——保持零依赖定位

## 三、验收口径（将来实现时）

- [ ] 双实例防护：第二个 `--daemon` 启动被拒绝且退出码非 0
- [ ] 崩溃自愈：watchdog 下 kill -9 子进程，≤2s 内重启并重新 online
- [ ] 优雅下线：`--daemon-stop` 后 discovery 名册中该设备状态为离线
- [ ] 状态迁移：旧 state 目录在新版本拉起后直接恢复身份，不需重新入网
- [ ] 托管配置实测：systemd unit 在重启宿主后自动拉起（环境 A 抽测）

## 四、参考实现素材

- systemd / supervisord 两份模板在外部环境产出并验证过配置语法，**尚未合入本仓库**
  （`contrib/` 目录缺位——2026-12-16 验收时发现并更正此节；合入前按本仓库路径与
  命令行实际参数校正 ExecStart / command 行）

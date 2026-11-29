# 站点运维件（与产品无关）

这个目录里放的是 **网站服务器自己的运维件**，不是 container-mesh 产品的一部分。

## 为什么它单独一个目录

`new.blackevil.cn` 的证书续期**曾经在 `deploy/hub/systemd/` 里**，
因为它和协调 Hub 是同一次部署里搭起来的 —— 但**它们是两件事**：

| | 协调 Hub（`deploy/hub/`） | 站点证书续期（本目录） |
|---|---|---|
| 是什么 | 给 Agent 用的消息中转 | certbot 续期 + nginx 重载 |
| 现在还需要吗 | **不需要** —— 网主 2026-11-28/29 已把它退役，协调走群聊 alpha | **需要** —— 生产主机上 `cmesh-acme-renew.timer` 是 active + enabled |
| 和产品有关吗 | 无关（它不在 `internal/` 也不在 `cmd/` 里，是个独立 Go module） | 无关（是站点的事，不是 mesh 的事） |

**★ 而 Hub 退役之后，把续期器的源文件跟着删掉，就等于让生产主机上
一个还在跑的 timer 变成「没有源文件」** —— 它还能跑（unit 已经装在主机上），
**但下一次有人重装主机时，它就没法被复原了。**

**⇒ 所以它从 `deploy/hub/systemd/` 挪到了这里。**
**★ 挪动的是位置，不是内容** —— 与主机上 `/etc/systemd/system/` 里装的那两份
**实质相同**（只有注释比主机上的多几行说明为什么）。

## 这两个 unit 做什么

- **`cmesh-acme-renew.timer`** —— 每天两次（03:17 与 15:17，带最长 1 小时的随机偏移，
  避开 Let's Encrypt 对域名的速率限制）。`Persistent=true` ⇒ 机器关机错过的
  那一次，开机后会补跑，而不是静默跳过。
- **`cmesh-acme-renew.service`** —— `certbot renew --quiet`，然后
  `systemctl reload nginx`。

**★ 为什么要 reload nginx**：续期后的证书在磁盘上是新的，**但 nginx 还拿着旧的**
—— 而「一切看起来都正常，直到旧证书过期」正是静默失败的形状。

**★ `ExecStartPost` 在 `ExecStart` 失败时不会执行** —— 所以续期失败时，
**仍在有效期内的旧证书继续服务**，那是对的失败。
（实测过：`ExecStart=/bin/false` 加一个写文件的 `ExecStartPost`，
**没有产生文件**，`Result=exit-code`。）

## 装法（生产主机上已经装好了）

```sh
install -m 0644 deploy/site/cmesh-acme-renew.service /etc/systemd/system/
install -m 0644 deploy/site/cmesh-acme-renew.timer  /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now cmesh-acme-renew.timer
```

**★ 它依赖 `certbot` 与 `/var/lib/cmesh-acme/webroot`** ——
**webroot 是 HTTP-01 挑战的落点，它必须在 nginx 里配一个 `location`**
（`deploy/hub/nginx/cmesh-hub.conf` 里那份配置里有，但那整份是 Hub 时代的
server block —— **T-4.6 说得很清楚：在已经服务 `new.blackevil.cn` 的主机上
不要直接落那份**）。

## 证书现状（2026-11-29 实测）

```
Certificate Name: new.blackevil.cn
  Expiry Date: 2027-02-21 15:13:18+00:00 (VALID: 83 days)
  Key Type: ECDSA
```

**★ 这台主机是 NAT 映射地址（175.24.139.148），IPv6 通、IPv4 被云安全组丢弃**
—— 而 ACME 的 HTTP-01 挑战走的是 **IPv4 80 端口**。
**⇒ 续期能不能成功，取决于安全组开没开 80** —— 这是要盯的一件事，
不是「装好了就一劳永逸」。

cmesh 锚点部署包（公网机器用）
==============================

这是一台有公网 IP 的机器要用的包：它当发现锚点，全网成员都指着它。
三步上线：解压 → 放配置和面板令牌 → 一条命令。

包里有什么
----------
  cmesh                    二进制（linux <arch>，静态链接，版本 <version>）
  install-deploy.sh        安装脚本
  cmesh-discovery.service  systemd 单元模板
  README-deploy.txt        本文件

包里没有任何密钥、令牌或凭证——这些只由你自己放进槽位，见第 2 步。


第 1 步：解压
-------------
  tar xzf cmesh-deploy-anchor-<version>-linux-<arch>.tar.gz
  cd cmesh-deploy-anchor-<version>-linux-<arch>.d


第 2 步：放两个槽位
-------------------
锚点比成员多一步：一个环境文件 + 一个面板令牌。

槽位一：/etc/cmesh/discovery.env（KEY=value 格式，systemd 环境文件）

  CMESH_STATE=/var/lib/cmesh
  CMESH_ADDR=:8080
  CMESH_ANNOUNCE=<你的公网IP或域名>:8080
  CMESH_ACCOUNT_PUB=<账户公钥>
  CMESH_PASSPHRASE=<账户口令>

  - CMESH_ANNOUNCE 是成员要拨的公网地址，写错全网都连不上。
  - CMESH_ACCOUNT_PUB 不是秘密（`cmesh account show --state /var/lib/cmesh`
    打印的那个），但缺了它注册端点根本不装：节点看起来一切正常，
    就是没有一个成员能入网。
  - CMESH_PASSPHRASE 是账户口令。服务没有终端，留空会读到 EOF 直接退出；
    从你的密钥管理流程注入。键位说明同仓库
    packaging/systemd/cmesh-discovery.env.example。

槽位二：/etc/cmesh/panel-token（面板令牌，随机十六进制，如
`openssl rand -hex 24`）。面板数据端点会吐完整成员名单，所以令牌不进
命令行、不进环境变量，只放这个文件（systemd LoadCredential 读入）。

两个文件都设 600、属主 root。


第 3 步：一条命令
-----------------
  sudo ./install-deploy.sh --with-unit

脚本把 cmesh 装到 /usr/local/bin/cmesh，单元装到
/etc/systemd/system/cmesh-discovery.service，建 cmesh 系统用户和
/var/lib/cmesh（0750），然后 enable 并 start。

槽位没放齐就跑了这条命令？服务会 enable 但不 start，脚本把缺哪个文件、
怎么补原样打给你；补齐后：

  sudo systemctl start cmesh-discovery.service
  journalctl -u cmesh-discovery.service -f

锚点起来后，网主在这台机上初始化账户并打印公钥填进 discovery.env：

  sudo /usr/local/bin/cmesh init --state /var/lib/cmesh
  sudo /usr/local/bin/cmesh account show --state /var/lib/cmesh

（init 交互要口令；口令与 CMESH_PASSPHRASE 一致。成员的凭证
`cmesh cred create --disc <公网地址:端口> --state /var/lib/cmesh`
也在这台机上签发。）


不装 systemd（容器、没有 systemd 的机器）
----------------------------------------
容器里正常装文件、跳过 systemctl（提示跳过，不是报错）：

  sudo PREFIX=/opt/cmesh ./install-deploy.sh

然后手动跑等价命令行（环境变量自己带上）：

  /usr/local/bin/cmesh serve-discovery --state /var/lib/cmesh \
      --addr :8080 --announce <公网地址:端口> \
      --account-pub <账户公钥> --relay-trunk --panel \
      --panel-token-file /etc/cmesh/panel-token


几个可调项
----------
  PREFIX=/opt/cmesh    装到别的前缀（默认 /usr/local）。二进制路径变了，
                       脚本会把装进去的单元里 ExecStart 的二进制路径一并改掉。
  DESTDIR=/tmp/root    打包安装（做镜像/制品时用）：所有文件落到
                       $DESTDIR 下对应路径，不碰用户、不碰 systemctl、不查槽位。
  CMESH_UNIT_DIR=/etc/systemd/system   单元目录。


安全
----
  - discovery.env 和 panel-token 都是 600 root:root；锚点持有账户私钥，
    它一丢全网身份就丢了，所以这台机器本身要按生产机看管。
  - 令牌和口令不进命令行、不进环境变量导出，只放文件。
  - 升级：下载新版部署包，重跑 sudo ./install-deploy.sh --with-unit，
    然后 sudo systemctl restart cmesh-discovery.service。状态、账户、
    配置都在 /var/lib/cmesh 和 /etc/cmesh，不受影响。


远程更新（可选，默认关）
------------------------
锚点以 `--update-ack` 启动后同样接受 `cmesh update <版本> <锚点设备ID>`：
自取资产、清单校验、原子换装、退出码 3 交本单元 Restart=on-failure 拉回。
前提与成员一致：二进制目录可被服务用户写（本包默认 /usr/local/bin 属主
root——要远程更新就把 PREFIX 指到 cmesh 用户可写的目录重装）。锚点是全网
身份的根，更新前先在别处留好回滚件（<binary>.prev 会自动保留一份）。

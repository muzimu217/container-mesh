cmesh 成员部署包（内网节点用）
================================

这是一台没有公网的内网机器要用的包。三步上线：解压 → 放凭证 → 一条命令。

包里有什么
----------
  cmesh                 二进制（linux <arch>，静态链接，版本 <version>）
  install-deploy.sh     安装脚本
  cmesh-member.service  systemd 单元模板
  README-deploy.txt     本文件

包里没有凭证，也不应该有。凭证只由你自己放进槽位，见第 2 步。


第 1 步：解压
-------------
  tar xzf cmesh-deploy-member-<version>-linux-<arch>.tar.gz
  cd cmesh-deploy-member-<version>-linux-<arch>.d


第 2 步：放凭证
---------------
凭证槽位：/var/lib/cmesh-member/cred.txt

内容就是网主在锚点机上执行 `cmesh cred create` 打印的那串 `cmesh1.` 开头的
字符串，整个文件只有这一行纯文本，不加引号、不加别的字。`cmesh join
--cred-file` 读取时忽略首尾空白，所以行尾有没有换行都行。

还没人发你凭证？找网主要。网主在锚点机上生成：

  sudo cmesh cred create --disc <锚点地址:端口> --state /var/lib/cmesh

注意：凭证就是入网权限，谁拿到谁就能以这张网的设备身份加入。发给你之后
别人就不用再发了；泄露了让网主 `cmesh cred revoke`。


第 3 步：一条命令
-----------------
  sudo ./install-deploy.sh --with-unit

脚本做三件事：把 cmesh 装到 /usr/local/bin/cmesh；把单元装到
/etc/systemd/system/cmesh-member.service；建 cmesh 系统用户和
/var/lib/cmesh-member（0700），然后 enable 并 start 服务。

凭证还没放就跑了这条命令？服务会 enable 但不 start，脚本会把上面的槽位
和要敲的命令原样打给你；放好凭证后：

  sudo systemctl start cmesh-member.service
  journalctl -u cmesh-member.service -f

看到自己出现在面板的成员列表里，就上线了。


不装 systemd（容器、没有 systemd 的机器）
----------------------------------------
容器里正常装文件、跳过 systemctl（提示跳过，不是报错）：

  sudo PREFIX=/opt/cmesh ./install-deploy.sh

单元文件装到哪由 CMESH_UNIT_DIR 决定（默认 /etc/systemd/system）；容器里
没有这个目录树也无妨，单元只是个文件。然后手动跑同样的命令行：

  /usr/local/bin/cmesh join --state /var/lib/cmesh-member \
      --cred-file /var/lib/cmesh-member/cred.txt

只是要先自己建好 /var/lib/cmesh-member 并把凭证放进去（上面的第 2 步）。


几个可调项
----------
  PREFIX=/opt/cmesh    装到别的前缀（默认 /usr/local）。二进制路径变了，
                       脚本会把装进去的单元里 ExecStart 的二进制路径一并改掉。
  DESTDIR=/tmp/root    打包安装（做镜像/制品时用）：所有文件落到
                       $DESTDIR 下对应路径，不碰用户、不碰 systemctl、不查槽位。
  CMESH_UNIT_DIR=/etc/systemd/system   单元目录。


这个单元是"最小形状"
--------------------
ExecStart 只有 `join --state ... --cred-file ...`：没配 --listen，也没配
--relay-trunk。含义：这台成员能主动连上别人（锚点、其他成员），但别人
没法反向拨到它，也收不到中转会话。文件互传、消息、跑远程命令里"它主动
发起"的那半都正常。要完整形状（监听端点 + 干道），参考仓库里
packaging/systemd/cmesh-member.service 和 cmesh-member.env.example 的
配置方式，改动这个单元的 ExecStart 即可。


安全
----
  - cred.txt 权限 600、属主 cmesh:cmesh；目录 0700。别把它打进镜像、
    截图或贴到群里。
  - 单元里凭证走 --cred-file 而不是命令行参数，就是为了不进
    /proc/<pid>/cmdline。
  - 升级：下载新版部署包，重跑 sudo ./install-deploy.sh --with-unit
    （会覆盖二进制和单元，凭证和状态在 /var/lib/cmesh-member，不受影响），
    然后 sudo systemctl restart cmesh-member.service。


远程更新（可选，默认关）
------------------------
以 `--update-ack` 启动的成员接受 `cmesh update <版本> <设备ID>`：它自己从
官方发布源取资产、按清单校验、原子换装（旧二进制留作 <binary>.prev），
然后以退出码 3 结束——本单元的 Restart=on-failure 会拉起新版本。

三个前提，缺一不可：
  1. 成员以 --update-ack 启动（本单元默认没带，加在 ExecStart 里）；
  2. 成员可被拨到（有 --listen 端点，或挂了 --relay-trunk）——本最小
     形状不可被拨到，远程更新到不了它，走手动升级（见上）；
  3. 二进制目录可被 cmesh 用户写（本包默认装到 /usr/local/bin，属主
     root——要远程更新就把 PREFIX 指到 cmesh 用户可写的目录重装）。

无监督者直跑的成员更新后不会自己回来，要手动再启动一次。

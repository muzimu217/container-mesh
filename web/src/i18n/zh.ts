// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// 中文词典：key 的唯一事实来源（Dict 类型由此推导，en.ts 逐 key 对齐）。
// 文案口径见 /tmp/panel-copy-rework/report.md 术语表：网络 / 接入点 /
// 面板凭证 / 本地 / 3D 拓扑 / 保存并接入。新增词条时 zh 与 en 必须同步。

export const zh = {
  'common.cancel': '取消',
  'common.close': '关闭',
  'common.local': '本地',
  'common.loadData': '载入数据',
  'common.saveAndConnect': '保存并接入',

  'onboarding.addNetwork': '添加网络',
  'onboarding.subtitle': '通过接入点地址与面板凭证，接入一张私有网络。',

  'form.name': '网络名称',
  'form.nameOptional': '选填 · 留空自动命名',
  'form.namePlaceholder': '例如：生产环境 · 办公室',
  'form.base': '接入点地址',
  'form.baseHover': '发现节点的公网地址；留空表示面板与发现节点同机部署',
  'form.basePlaceholder': 'http://192.168.1.10:8080（留空 = 本地）',
  'form.credential': '面板凭证',
  'form.credentialHover': '以 X-Panel-Token 请求头发送，不进入 URL',
  'form.credentialPlaceholder': '粘贴 panel token',
  'form.errCredential': '请输入面板凭证',
  'form.errBase': '接入点地址需以 http:// 或 https:// 开头',

  'switcher.title': '切换网络',
  'switcher.select': '选择网络',
  'switcher.remove': '移除该网络',
  'switcher.removeAria': '移除网络 {name}',
  'switcher.add': '添加网络',

  'skeleton.title': '尚未接入',
  'skeleton.hint': '在顶栏输入面板凭证后载入数据。',
  'skeleton.pending': '待载入',
  'skeleton.rosterPending': '设备列表待载入',
  'skeleton.slot1': '在线设备 / 设备总数',
  'skeleton.slot2': '全网实时上下行速率',
  'skeleton.slot3': '累计总流量 & 通道结构',
  'skeleton.slot4': '中转节点',

  'strip.prompt1': '输入面板凭证载入数据 · 启动发现节点的终端会打印 ',
  'strip.prompt2': '，请勿外传',

  'status.online': '在线',
  'status.offline': '离线',
  'status.anchor': '锚点',
  'status.member': '成员',
  'status.legend': '设备角色与在线状态',
  'status.heartbeat': '心跳状态',
  'status.noEndpoint': '未公告直连端点',
  'status.noEndpointHint': '未公告直连端点，无法据此判断中继是否可达。',
  'status.rateLimited': '请求受限',
  'status.notConnected': '未连接',
  'status.cached': '缓存',
  'status.live': '实时',

  'banner.title': '发现节点连接中断 · 当前为缓存数据',
  'banner.unaffected': '已建立的点对点直连不受影响，',
  'banner.retryTail': '后自动重试。',
  'banner.retry': '立即重试',
  'banner.rateLimit': '请求过于频繁，面板暂时限流。',
  'banner.tokenLimit': '凭证验证失败次数过多，请核对面板凭证。',
  'banner.retryIn': '{seconds} 秒后自动重试。',
  'banner.retrying': '正在自动重试…',
  'banner.snapshot': '当前显示上次同步的快照（v{version}）。',
  'probe.start': '立即探测',
  'probe.running': '探测中…',
  'probe.waiting': '等待重试',

  'nav.standard': '设备',
  'nav.topology': '谁连着谁',
  'nav.menu': '打开导航菜单',
  'nav.intensity': '流光强度',
  'nav.intensityHover': '调整流光背景动画强度',

  'theme.light': '亮色',
  'theme.dark': '暗色',
  'theme.auto': '自动',
  'theme.toggleAria': '切换主题',
  'theme.titleLight': '主题：亮色（点击切换到暗色）',
  'theme.titleDark': '主题：暗色（点击切换到自动）',
  'theme.titleAuto': '主题：自动（点击切换到亮色）',

  'sync.title': '同步 /api/mesh',

  'settings.title': '设置',
  'settings.language': '语言',
  'settings.theme': '主题',
  'settings.guide': '使用指引',
  'settings.guide1': '启动发现节点。',
  'settings.guide2': '终端打印面板凭证（panel token）。',
  'settings.guide3': '填入接入点地址与面板凭证。',
  'settings.guide4': '保存并接入。',

  'modal.title': '添加网络',

  'boundary.title': '真实 `/api/mesh` 接口实时响应与产品事实边界验证',
  'boundary.backStandard': '返回标准面板',
  'boundary.toTopology': '进入 3D 拓扑',
  'boundary.getRoster': 'GET /api/mesh (实时设备列表)',
  'boundary.part1Title': '第一部分：当前已完成的核心事实能力',
  'boundary.part1Intro':
    '以下能力已在 `cmesh` 核心架构中验证完成，并在本客户端容器详情检视器中提供真实交互闭环：',
  'boundary.cap1': '用户态私有组网（不要求 root、不要求 CAP_NET_ADMIN、不依赖 TUN）',
  'boundary.cap2': '中转节点与设备列表发现（account_id / roster_version / endpoints）',
  'boundary.cap3': '容器间点对点加密消息发送（Userspace Message Stream）',
  'boundary.cap4': '大文件分片流式传输与 SHA-256 校验',
  'boundary.cap5': '真实按需 RTT 往返延迟探测（不编造后台常驻虚假曲线）',
  'boundary.cap6': '白名单受控远程命令执行（仅允许授权白名单指令）',
  'boundary.part2Title': '第二部分：后续产品化扩展能力（界面仅做预留，绝不伪造）',
  'boundary.reserved1Title': '加群邀请码生命周期',
  'boundary.reserved1Desc': '：一键入网、过期时间与吊销管理（已预留槽位）',
  'boundary.reserved2Title': '一机多网与多租网切换',
  'boundary.reserved2Desc':
    '：单客户端同时挂载多个隔离网络（面板顶栏的多网络切换已上线；单客户端多挂载仍是预留能力）',
  'boundary.reserved3Title': '单文件零外部依赖内嵌分发',
  'boundary.reserved3Desc': '：通过 Go `go:embed` 将前端编译进单一二进制可执行文件',

  'data.defaultNetwork': '默认网络',
  'data.errCredentialRejected': '面板凭证被拒绝',
  'data.errUnreachable': '无法连接接入点，请检查地址与网络',
};

export type Dict = typeof zh;

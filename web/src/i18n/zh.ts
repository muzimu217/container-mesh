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
  'skeleton.rosterPending': '设备名册待载入',
  'skeleton.slot1': '在线节点 / 名册总数',
  'skeleton.slot2': '全网实时上下行速率',
  'skeleton.slot3': '累计总流量 & 通道结构',
  'skeleton.slot4': '自托管信任锚点',

  'strip.prompt1': '输入面板凭证载入数据 · 启动发现节点的终端会打印 ',
  'strip.prompt2': '，请勿外传',

  'status.online': '在线',
  'status.notConnected': '未连接',
  'status.cached': '缓存',
  'status.live': '实时',

  'banner.title': '发现节点连接中断 · 当前为缓存数据',
  'banner.unaffected': '已建立的点对点直连不受影响，',
  'banner.retryTail': '后自动重试。',
  'banner.retry': '立即重试',

  'nav.standard': '探针台',
  'nav.topology': '3D 拓扑',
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
};

export type Dict = typeof zh;

// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// 网络列表：本浏览器保存的各网络接入凭证。
//
// 一条凭证 = 一张网络的取数入口：接入点地址（锚点）+ 面板凭证
// （X-Panel-Token）。持同一凭证的设备共享同一网络视图，凭证只读取
// 网络状态。多条凭证并存，顶栏切换；切换即离开旧网络，旧网络数据
// 立刻清空，互不混用。
//
// 凭证只存在这个浏览器的 localStorage；旧版的单凭证格式自动迁移为
// 一条「默认网络」。

import type { Dict } from '../i18n/zh';

/**
 * 默认网络名的词典哨兵：storage 里存 key（zh.ts 的 data.* 分区，与语言
 * 无关），展示层用 t() 翻译；用户输入的名字原样存储。
 */
export const DEFAULT_NETWORK_NAME: keyof Dict = 'data.defaultNetwork';

export interface KeyringEntry {
  id: string;
  name: string;
  /** 接入点根地址；'' = 本地（面板与发现节点同机）。 */
  baseUrl: string;
  token: string;
  addedAt: number;
  /**
   * 鉴权方式判别字段。缺省（undefined）= 令牌条目：X-Panel-Token 取数。
   * 'session' = 登录会话条目：baseUrl ''（本来源）+ token ''，取数靠同源
   * 会话 cookie，不发令牌头。仅登录成功后由 makeSessionEntry 写入。
   */
  auth?: 'session';
}

const KEYRING_KEY = 'cmesh.keyring.v1';
const ACTIVE_KEY = 'cmesh.keyring.active';
const LEGACY_TOKEN_KEY = 'cmesh.panel.token';

/** 归一接入点地址：去空白、去尾部斜杠；粘贴了 /panel 后缀的顺手剥掉。 */
export function normalizeBaseUrl(raw: string): string {
  let v = raw.trim();
  if (!v) return '';
  v = v.replace(/\/+$/, '');
  v = v.replace(/\/panel\/?$/, '');
  return v.replace(/\/+$/, '');
}

function newId(): string {
  try {
    if (typeof crypto !== 'undefined' && crypto.randomUUID) return crypto.randomUUID();
  } catch {
    /* fall through */
  }
  return `k-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

export function makeEntry(name: string, baseUrl: string, token: string): KeyringEntry {
  const base = normalizeBaseUrl(baseUrl);
  const trimmed = name.trim();
  return {
    id: newId(),
    name: trimmed || (base ? hostOf(base) : DEFAULT_NETWORK_NAME),
    baseUrl: base,
    token: token.trim(),
    addedAt: Date.now(),
  };
}

/**
 * 登录成功后写入的「本来源」会话条目：baseUrl ''（= 本地）+ token ''，
 * 取数走同源会话 cookie（见 panelRequest 的 credentials 契约），不发
 * X-Panel-Token。钥匙串为空时登录页是首屏，登录成功即接入本条。
 */
export function makeSessionEntry(): KeyringEntry {
  return {
    id: newId(),
    name: DEFAULT_NETWORK_NAME,
    baseUrl: '',
    token: '',
    auth: 'session',
    addedAt: Date.now(),
  };
}

/** 该条目是否为登录会话条目（而非令牌条目）。 */
export function isSessionEntry(entry: KeyringEntry): boolean {
  return entry.auth === 'session';
}

export function loadKeyring(): { entries: KeyringEntry[]; activeId: string | null } {
  try {
    const raw = window.localStorage.getItem(KEYRING_KEY);
    if (raw !== null) {
      const parsed = JSON.parse(raw) as KeyringEntry[];
      if (Array.isArray(parsed)) {
        const entries = parsed.filter(
          (e) => e && typeof e.id === 'string' && typeof e.token === 'string'
        );
        const activeId = window.localStorage.getItem(ACTIVE_KEY);
        return {
          entries,
          activeId: entries.some((e) => e.id === activeId)
            ? (activeId as string)
            : entries[0]?.id ?? null,
        };
      }
    }
    // 旧版单凭证格式：存量用户无痛升级为一条「默认网络」。
    const legacy = window.localStorage.getItem(LEGACY_TOKEN_KEY);
    if (legacy) {
      const entry: KeyringEntry = {
        id: newId(),
        name: DEFAULT_NETWORK_NAME,
        baseUrl: '',
        token: legacy,
        addedAt: Date.now(),
      };
      window.localStorage.setItem(KEYRING_KEY, JSON.stringify([entry]));
      window.localStorage.setItem(ACTIVE_KEY, entry.id);
      window.localStorage.removeItem(LEGACY_TOKEN_KEY);
      return { entries: [entry], activeId: entry.id };
    }
  } catch {
    /* 私密模式：凭证列表不持久化，本轮会话内仍可用 */
  }
  return { entries: [], activeId: null };
}

export function persistKeyring(entries: KeyringEntry[], activeId: string | null): void {
  try {
    window.localStorage.setItem(KEYRING_KEY, JSON.stringify(entries));
    if (activeId) window.localStorage.setItem(ACTIVE_KEY, activeId);
    else window.localStorage.removeItem(ACTIVE_KEY);
  } catch {
    /* 私密模式 */
  }
}

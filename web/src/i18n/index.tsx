// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// 多语言基础设施（零依赖）：zh + en 词典、React Context、useLang()。
// 持久化在 localStorage 的 cmesh.lang；未选择时跟随系统语言
//（navigator.languages 里 zh 优先于 en 之外的判断，默认 zh）。
// 切换语言时同步 document.documentElement.lang，供无障碍与字体回退使用。

import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { zh, type Dict } from './zh';
import { en } from './en';

export type Lang = 'zh' | 'en';
export type TKey = keyof Dict;

const DICTS: Record<Lang, Dict> = { zh, en };
const LANG_KEY = 'cmesh.lang';

function detectLang(): Lang {
  try {
    const saved = window.localStorage.getItem(LANG_KEY);
    if (saved === 'zh' || saved === 'en') return saved;
  } catch {
    /* 私密模式：不持久化，仅本轮会话生效 */
  }
  if (typeof navigator !== 'undefined' && navigator.languages) {
    for (const tag of navigator.languages) {
      const low = tag.toLowerCase();
      if (low.startsWith('zh')) return 'zh';
      if (low.startsWith('en')) return 'en';
    }
  }
  return 'zh';
}

type LangContextValue = {
  lang: Lang;
  setLang: (lang: Lang) => void;
  /** 取词条；params 做 {name} 形式的占位符替换。未知 key 原样返回。 */
  t: (key: TKey, params?: Record<string, string | number>) => string;
};

const LangContext = createContext<LangContextValue | null>(null);

export function LangProvider({ children }: { children: React.ReactNode }) {
  const [lang, setLangState] = useState<Lang>(detectLang);

  const setLang = useCallback((next: Lang) => {
    setLangState(next);
    try {
      window.localStorage.setItem(LANG_KEY, next);
    } catch {
      /* 私密模式 */
    }
  }, []);

  useEffect(() => {
    document.documentElement.lang = lang === 'zh' ? 'zh-CN' : 'en';
  }, [lang]);

  const t = useCallback(
    (key: TKey, params?: Record<string, string | number>) => {
      let text: string = DICTS[lang][key] ?? key;
      if (params) {
        for (const [name, value] of Object.entries(params)) {
          text = text.replaceAll(`{${name}}`, String(value));
        }
      }
      return text;
    },
    [lang]
  );

  const value = useMemo(() => ({ lang, setLang, t }), [lang, setLang, t]);

  return <LangContext.Provider value={value}>{children}</LangContext.Provider>;
}

export function useLang(): LangContextValue {
  const ctx = useContext(LangContext);
  if (!ctx) throw new Error('useLang must be used inside <LangProvider>');
  return ctx;
}

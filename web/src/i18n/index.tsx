// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

import React, {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  detectLang,
  languages,
  loadDictionary,
  saveLang,
  translator,
  type Lang,
  type Translate,
} from './catalog';
import { zh, type Dict } from './zh';
export * from './catalog';

type LangContextValue = {
  lang: Lang;
  setLang: (lang: Lang) => void;
  pendingLang: Lang | null;
  /** 取词条；params 做 {name} 形式的占位符替换。未知 key 原样返回。 */
  t: Translate;
};

const LangContext = createContext<LangContextValue | null>(null);

type ActiveLanguage = { lang: Lang; dict: Partial<Dict> };

function LangBootPlaceholder() {
  return (
    <div
      role="status"
      aria-live="polite"
      className="min-h-screen flex items-center justify-center bg-[#060B16] text-slate-400"
    >
      <div className="flex items-center gap-2 text-xs font-mono tracking-wider">
        <span className="size-3 rounded-full border-2 border-sky-400/80 border-t-transparent animate-spin" />
        <span>连屿 IsleMesh</span>
      </div>
    </div>
  );
}

export function LangProvider({ children }: { children: React.ReactNode }) {
  const [initialLang] = useState<Lang>(detectLang);
  const [active, setActive] = useState<ActiveLanguage | null>(() =>
    initialLang === 'zh' ? { lang: 'zh', dict: zh } : null
  );
  const [pendingLang, setPendingLang] = useState<Lang | null>(() =>
    initialLang === 'zh' ? null : initialLang
  );
  const requestIdRef = useRef(0);

  useEffect(() => {
    if (initialLang === 'zh') return;
    let cancelled = false;
    const requestId = ++requestIdRef.current;
    loadDictionary(initialLang)
      .then((dict) => {
        if (cancelled || requestIdRef.current !== requestId) return;
        setActive({ lang: initialLang, dict });
        setPendingLang(null);
      })
      .catch(() => {
        if (cancelled || requestIdRef.current !== requestId) return;
        setActive({ lang: 'zh', dict: zh });
        setPendingLang(null);
      });
    return () => {
      cancelled = true;
    };
  }, [initialLang]);

  const setLang = useCallback((next: Lang) => {
    if (next === pendingLang) return;
    const current = active?.lang;
    if (next === current) {
      if (pendingLang !== null) {
        requestIdRef.current++;
        setPendingLang(null);
        saveLang(next);
      }
      return;
    }
    const requestId = ++requestIdRef.current;
    setPendingLang(next);
    loadDictionary(next)
      .then((dict) => {
        if (requestIdRef.current !== requestId) return;
        saveLang(next);
        setActive({ lang: next, dict });
        setPendingLang(null);
      })
      .catch(() => {
        if (requestIdRef.current !== requestId) return;
        setPendingLang(null);
      });
  }, [active?.lang, pendingLang]);

  const activeLang = active?.lang ?? 'zh';
  const activeDict = active?.dict ?? zh;
  const t = useMemo(() => translator(activeLang, activeDict), [activeLang, activeDict]);
  useEffect(() => {
    if (!active) return;
    document.documentElement.lang = languages[active.lang].tag;
    document.title = t('meta.title');
    document.querySelector('meta[property="og:title"]')?.setAttribute('content', document.title);
    document.querySelectorAll('meta[name="description"],meta[property="og:description"]').forEach(el =>
      el.setAttribute('content', t('meta.description')));
  }, [active, t]);

  const value = useMemo(
    () => ({ lang: active?.lang ?? initialLang, setLang, pendingLang, t }),
    [active?.lang, initialLang, setLang, pendingLang, t]
  );

  if (!active) {
    return <LangBootPlaceholder />;
  }

  return <LangContext.Provider value={value}>{children}</LangContext.Provider>;
}

export function useLang(): LangContextValue {
  const ctx = useContext(LangContext);
  if (!ctx) throw new Error('useLang must be used inside <LangProvider>');
  return ctx;
}

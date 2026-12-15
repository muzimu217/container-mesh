// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { detectLang, languages, saveLang, translator, type Lang, type Translate } from './catalog';
export * from './catalog';

type LangContextValue = {
  lang: Lang;
  setLang: (lang: Lang) => void;
  /** 取词条；params 做 {name} 形式的占位符替换。未知 key 原样返回。 */
  t: Translate;
};

const LangContext = createContext<LangContextValue | null>(null);

export function LangProvider({ children }: { children: React.ReactNode }) {
  const [lang, setLangState] = useState<Lang>(detectLang);

  const setLang = useCallback((next: Lang) => {
    setLangState(next);
    saveLang(next);
  }, []);

  const t = useMemo(() => translator(lang), [lang]);
  useEffect(() => {
    document.documentElement.lang = languages[lang].tag;
    document.title = t('meta.title');
    document.querySelector('meta[property="og:title"]')?.setAttribute('content', document.title);
    document.querySelectorAll('meta[name="description"],meta[property="og:description"]').forEach(el =>
      el.setAttribute('content', t('meta.description')));
  }, [lang, t]);

  const value = useMemo(() => ({ lang, setLang, t }), [lang, setLang, t]);

  return <LangContext.Provider value={value}>{children}</LangContext.Provider>;
}

export function useLang(): LangContextValue {
  const ctx = useContext(LangContext);
  if (!ctx) throw new Error('useLang must be used inside <LangProvider>');
  return ctx;
}

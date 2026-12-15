// SPDX-License-Identifier: AGPL-3.0-or-later
import { zh, type Dict } from './zh.ts';
import { zhTW } from './zh-TW.ts';
import { en } from './en.ts';
import { ja } from './ja.ts';
import { es } from './es.ts';

export const languages = {
  zh: { tag: 'zh-CN', flag: '🇨🇳', dict: zh },
  'zh-TW': { tag: 'zh-TW', flag: '🇹🇼', dict: zhTW },
  en: { tag: 'en', flag: '🇺🇸', dict: en },
  ja: { tag: 'ja', flag: '🇯🇵', dict: ja },
  es: { tag: 'es', flag: '🇪🇸', dict: es },
} satisfies Record<string, { tag: string; flag: string; dict: Dict }>;

export type Lang = keyof typeof languages;
export type TKey = keyof Dict;
export type Translate = (key: TKey, params?: Record<string, string | number>) => string;
export const languageKeys = Object.keys(languages) as Lang[];
const LANG_KEY = 'cmesh.lang';

export function detectLang(): Lang {
  try {
    const saved = localStorage.getItem(LANG_KEY);
    if (saved && Object.hasOwn(languages, saved)) return saved as Lang;
  } catch { /* Storage may be disabled. */ }
  for (const tag of navigator.languages ?? [navigator.language]) {
    const lower = tag.toLowerCase();
    if (/^zh-(hant|tw|hk|mo)(-|$)/.test(lower)) return 'zh-TW';
    const match = languageKeys.find(key => lower === key.toLowerCase() || lower.startsWith(`${key.toLowerCase()}-`));
    if (match) return match;
  }
  return 'zh';
}

export function saveLang(lang: Lang) {
  try { localStorage.setItem(LANG_KEY, lang); } catch { /* Session only. */ }
}

export function translator(lang: Lang): Translate {
  const { dict } = languages[lang];
  return (key, params) => {
    const text = Object.hasOwn(dict, key) ? dict[key] : key;
    return params ? text.replace(/\{(\w+)\}/g, (match, name) => String(params[name] ?? match)) : text;
  };
}

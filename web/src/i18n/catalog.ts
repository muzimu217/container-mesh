// SPDX-License-Identifier: AGPL-3.0-or-later
import { zh, type Dict } from './zh.ts';

export type Lang = 'zh' | 'zh-TW' | 'en' | 'ja' | 'es';

export const languages = {
  zh: { tag: 'zh-CN', flag: '🇨🇳', nativeName: '简体' },
  'zh-TW': { tag: 'zh-TW', flag: '🇹🇼', nativeName: '繁體' },
  en: { tag: 'en', flag: '🇺🇸', nativeName: 'English' },
  ja: { tag: 'ja', flag: '🇯🇵', nativeName: '日本語' },
  es: { tag: 'es', flag: '🇪🇸', nativeName: 'Español' },
} as const satisfies Record<Lang, { tag: string; flag: string; nativeName: string }>;

export type TKey = keyof Dict;
export type Translate = (key: TKey, params?: Record<string, string | number>) => string;
export const languageKeys = Object.keys(languages) as Lang[];
const LANG_KEY = 'cmesh.lang';

const localeLoaders: Record<Exclude<Lang, 'zh'>, () => Promise<Dict>> = {
  'zh-TW': () => import('./zh-TW.ts').then(({ zhTW }) => zhTW),
  en: () => import('./en.ts').then(({ en }) => en),
  ja: () => import('./ja.ts').then(({ ja }) => ja),
  es: () => import('./es.ts').then(({ es }) => es),
};

const dictionaries: Partial<Record<Lang, Dict>> = { zh };
const dictionaryLoads = new Map<Lang, Promise<Dict>>();

export function loadDictionary(lang: Lang): Promise<Dict> {
  const loaded = dictionaries[lang];
  if (loaded) return Promise.resolve(loaded);
  const pending = dictionaryLoads.get(lang);
  if (pending) return pending;
  const request = localeLoaders[lang as Exclude<Lang, 'zh'>]()
    .then((dict) => {
      dictionaries[lang] = dict;
      return dict;
    })
    .finally(() => {
      dictionaryLoads.delete(lang);
    });
  dictionaryLoads.set(lang, request);
  return request;
}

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

export function translator(lang: Lang, dict: Dict = dictionaries[lang] ?? zh): Translate {
  return (key, params) => {
    const text = Object.hasOwn(dict, key) ? dict[key] : key;
    return params ? text.replace(/\{(\w+)\}/g, (match, name) => String(params[name] ?? match)) : text;
  };
}

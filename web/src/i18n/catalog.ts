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

// 词典类型按 Partial<Dict> 放宽：zh 是基准（必有全量词条），en 跟随；
// 其余语言（zh-TW/ja/es）允许缺词条——translator 查不到时回退 zh，而不是
// 显示裸 key。回退默认（裁定）：新词条只补 zh/en，其余语言自然回退。
const localeLoaders: Record<Exclude<Lang, 'zh'>, () => Promise<Partial<Dict>>> = {
  'zh-TW': () => import('./zh-TW.ts').then(({ zhTW }) => zhTW),
  en: () => import('./en.ts').then(({ en }) => en),
  ja: () => import('./ja.ts').then(({ ja }) => ja),
  es: () => import('./es.ts').then(({ es }) => es),
};

const dictionaries: Partial<Record<Lang, Partial<Dict>>> = { zh };
const dictionaryLoads = new Map<Lang, Promise<Partial<Dict>>>();

export function loadDictionary(lang: Lang): Promise<Partial<Dict>> {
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

export function translator(lang: Lang, dict: Partial<Dict> = dictionaries[lang] ?? zh): Translate {
  return (key, params) => {
    // 查不到当前语言的词条时先回退 zh 词典，最后才落 key 本身：让只补
    // 了 zh/en 的词条在其他语言下显示中文而非 'login.title'。
    const text =
      (Object.hasOwn(dict, key) ? dict[key] : undefined) ??
      (Object.hasOwn(zh, key) ? zh[key] : undefined) ??
      key;
    return params ? text.replace(/\{(\w+)\}/g, (match, name) => String(params[name] ?? match)) : text;
  };
}

// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// 设置面板：① 语言（第一项，网主裁定 2026-12-11）② 主题（三态）③ 使用指引。
// 两个宿主：无网络时的首屏右栏（默认展开）；有网络时顶栏齿轮的弹层。
// 面板只负责内容与分区，卡片外壳由宿主提供（page / popover 样式一致）。

import { Monitor, Moon, Sun } from 'lucide-react';
import type { ColorSchemePreference } from './MinimalistProbeDashboard';
import { languageKeys, languages, useLang } from '../i18n';

export function SettingsPanel({
  isDark,
  colorSchemePref,
  onChangeColorSchemePref,
}: {
  isDark: boolean;
  colorSchemePref: ColorSchemePreference;
  onChangeColorSchemePref: (pref: ColorSchemePreference) => void;
}) {
  const { lang, setLang, pendingLang, t } = useLang();

  const labelClass = `text-[11px] font-mono tracking-wider ${
    isDark ? 'text-slate-500' : 'text-slate-400'
  }`;
  const segWrap = `flex items-center gap-1 p-1 rounded-lg ${
    isDark ? 'bg-slate-800/60' : 'bg-slate-100'
  }`;
  const segActive = 'bg-sky-600 text-white shadow-xs';
  const segIdle = isDark
    ? 'text-slate-400 hover:text-slate-100'
    : 'text-slate-500 hover:text-slate-900';

  const themeOptions = [
    { key: 'light' as const, label: t('theme.light'), icon: Sun },
    { key: 'dark' as const, label: t('theme.dark'), icon: Moon },
    // 系统跟随态的偏好键是 'system'，展示名沿用「自动」。
    { key: 'system' as const, label: t('theme.auto'), icon: Monitor },
  ];
  const guideSteps = [
    t('settings.guide1'),
    t('settings.guide2'),
    t('settings.guide3'),
    t('settings.guide4'),
  ];

  return (
    <div className="space-y-4">
      {/* ① Language — first item per the owner's 2026-12-11 order. */}
      <div>
        <div className={labelClass}>{t('settings.language')}</div>
        <div className={`mt-1.5 flex-wrap ${segWrap}`} role="group" aria-label={t('settings.language')}>
          {languageKeys.map((key) => {
            const isPending = pendingLang === key;
            return (
              <button
                key={key}
                lang={languages[key].tag}
                aria-pressed={lang === key}
                aria-busy={isPending || undefined}
                onClick={() => setLang(key)}
                className={`flex-1 basis-[76px] py-1.5 rounded-md whitespace-nowrap text-xs font-medium transition-colors cursor-pointer ${
                  lang === key ? segActive : segIdle
                } ${isPending ? 'cursor-wait' : ''}`}
              >
                <span aria-hidden="true">{languages[key].flag}</span>{' '}
                {isPending ? (
                  <span
                    aria-hidden="true"
                    className="inline-block align-middle h-3 w-10 rounded bg-current opacity-25 animate-pulse"
                  />
                ) : (
                  languages[key].nativeName
                )}
                {isPending && <span className="sr-only">{languages[key].nativeName}</span>}
              </button>
            );
          })}
        </div>
      </div>

      {/* ② Theme: light / dark / system, same three states as the header cycler. */}
      <div>
        <div className={labelClass}>{t('settings.theme')}</div>
        <div className={`mt-1.5 ${segWrap}`}>
          {themeOptions.map((opt) => (
            <button
              key={opt.key}
              onClick={() => onChangeColorSchemePref(opt.key)}
              className={`flex-1 px-2 py-1 rounded-md text-xs font-medium transition-colors flex items-center justify-center gap-1 cursor-pointer ${
                colorSchemePref === opt.key ? segActive : segIdle
              }`}
            >
              <opt.icon className="w-3.5 h-3.5 shrink-0" />
              <span>{opt.label}</span>
            </button>
          ))}
        </div>
      </div>

      {/* ③ Guide: four steps, one sentence each. */}
      <div>
        <div className={labelClass}>{t('settings.guide')}</div>
        <ol className="mt-1.5 space-y-1.5">
          {guideSteps.map((step, i) => (
            <li key={i} className="flex items-baseline gap-2 text-xs">
              <span
                className={`font-mono text-[10px] shrink-0 ${
                  isDark ? 'text-sky-400' : 'text-sky-700'
                }`}
              >
                {String(i + 1).padStart(2, '0')}
              </span>
              <span className={isDark ? 'text-slate-300' : 'text-slate-600'}>{step}</span>
            </li>
          ))}
        </ol>
      </div>

      <footer className={`text-xs ${isDark ? 'text-slate-400' : 'text-slate-500'}`}>
        {t('brand.signature')}
      </footer>
    </div>
  );
}

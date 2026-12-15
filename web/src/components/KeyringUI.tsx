// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// 网络接入的三块界面（文案一律中性企业语，不用比喻词）：
//   - RoomKeyForm：添加网络凭证的表单（首屏弹层与顶栏弹层共用）；
//   - OnboardingRoom：无任何网络时的首屏——空白画布 + 圆形添加按钮 +
//     默认展开的设置面板（网主裁定 2026-12-11）；点击圆钮打开添加弹层；
//   - RoomSwitcher：顶栏的多网络切换器。
//
// 语义（网主裁定 2026-12-09）：一条凭证接入一张私有网络；持同一凭证的
// 设备共享同一网络视图。接入点（锚点）只是网络的公网地址，不是权限主体。

import { useEffect, useRef, useState } from 'react';
import { Check, ChevronDown, KeyRound, Plus, Trash2 } from 'lucide-react';
import { KeyringEntry, normalizeBaseUrl } from '../data/keyring';
import { useLang } from '../i18n';
import { SettingsPanel } from './SettingsPanel';
import type { ColorSchemePreference } from './MinimalistProbeDashboard';

function hostOf(url: string): string {
  try {
    return new URL(url).host;
  } catch {
    return url;
  }
}

export type RoomKeySubmit = (name: string, baseUrl: string, token: string) => void;

export function RoomKeyForm({
  isDark,
  submitLabel,
  onSubmit,
  onCancel,
}: {
  isDark: boolean;
  submitLabel: string;
  onSubmit: RoomKeySubmit;
  onCancel?: () => void;
}) {
  const { t } = useLang();
  const [name, setName] = useState('');
  const [baseUrl, setBaseUrl] = useState('');
  const [token, setToken] = useState('');
  const [formError, setFormError] = useState<string | null>(null);

  const cardClass = isDark
    ? 'bg-slate-900/60 border border-white/[0.08]'
    : 'bg-white/80 border border-slate-200/80';
  const labelClass = `text-xs font-medium ${isDark ? 'text-slate-400' : 'text-slate-500'}`;
  const fieldClass = `w-full rounded-lg border px-3 py-2 text-sm placeholder:text-slate-400 focus:outline-none focus:border-sky-500 focus:ring-1 focus:ring-sky-500/40 ${
    isDark
      ? 'border-white/15 bg-slate-950 text-slate-100'
      : 'border-slate-300 bg-slate-50 text-slate-900'
  }`;

  const submit = () => {
    const key = token.trim();
    if (!key) {
      setFormError(t('form.errCredential'));
      return;
    }
    const base = normalizeBaseUrl(baseUrl);
    if (base && !/^https?:\/\//i.test(base)) {
      setFormError(t('form.errBase'));
      return;
    }
    setFormError(null);
    onSubmit(name, base, key);
  };

  return (
    <div className={`rounded-2xl p-5 space-y-3.5 ${cardClass}`}>
      <div className="space-y-1.5">
        <div className="flex items-center justify-between">
          <label className={labelClass} htmlFor="room-name">
            {t('form.name')}
          </label>
          <span className={`text-[11px] ${isDark ? 'text-slate-500' : 'text-slate-400'}`}>
            {t('form.nameOptional')}
          </span>
        </div>
        <input
          id="room-name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={t('form.namePlaceholder')}
          className={fieldClass}
          autoComplete="off"
        />
      </div>
      <div className="space-y-1.5">
        <label
          className={`${labelClass} cursor-help`}
          htmlFor="room-base"
          title={t('form.baseHover')}
        >
          {t('form.base')}
        </label>
        <input
          id="room-base"
          value={baseUrl}
          onChange={(e) => setBaseUrl(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') submit();
          }}
          placeholder={t('form.basePlaceholder')}
          className={fieldClass}
          autoComplete="off"
          inputMode="url"
        />
      </div>
      <div className="space-y-1.5">
        <label
          className={`${labelClass} cursor-help`}
          htmlFor="room-token"
          title={t('form.credentialHover')}
        >
          {t('form.credential')}
        </label>
        <input
          id="room-token"
          type="password"
          value={token}
          onChange={(e) => setToken(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') submit();
          }}
          placeholder={t('form.credentialPlaceholder')}
          className={`${fieldClass} font-mono`}
          autoComplete="off"
        />
      </div>
      {formError && (
        <div className={`text-xs font-medium ${isDark ? 'text-amber-400' : 'text-amber-600'}`}>
          {formError}
        </div>
      )}
      <div className="flex items-center gap-2 pt-1">
        <button
          onClick={submit}
          className="rounded-lg bg-sky-600 hover:bg-sky-700 text-white text-sm font-semibold px-4 py-2 cursor-pointer"
        >
          {submitLabel}
        </button>
        {onCancel && (
          <button
            onClick={onCancel}
            className={`rounded-lg border text-sm px-4 py-2 cursor-pointer ${
              isDark
                ? 'border-white/10 text-slate-300 hover:bg-white/5'
                : 'border-slate-200 text-slate-600 hover:bg-slate-100'
            }`}
          >
            {t('common.cancel')}
          </button>
        )}
      </div>
    </div>
  );
}

/**
 * 首屏：还没有任何网络时，整页即「空白画布 + 圆形添加按钮 + 设置面板」
 * （网主裁定 2026-12-11）。点击圆钮打开添加弹层；设置面板默认展开，
 * 语言为第一项。
 */
export function OnboardingRoom({
  isDark,
  onAdd,
  colorSchemePref,
  onChangeColorSchemePref,
}: {
  isDark: boolean;
  onAdd: () => void;
  colorSchemePref: ColorSchemePreference;
  onChangeColorSchemePref: (pref: ColorSchemePreference) => void;
}) {
  const { t } = useLang();
  const textMuted = isDark ? 'text-slate-400' : 'text-slate-500';
  const cardClass = isDark
    ? 'bg-slate-900/60 border border-white/[0.08]'
    : 'bg-white/80 border border-slate-200/80';

  // 新手引导：仅首启（localStorage 记忆）且空态时出现；三步可跳过。
  const [showCoach, setShowCoach] = useState(false);
  const [coachStep, setCoachStep] = useState(0); // 0=添加 1=贴钥匙 2=看设备
  const addBtnRef = useRef<HTMLDivElement | null>(null);
  const settingsRef = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    try {
      if (localStorage.getItem('cm-onboarding-done')) return;
      const timer = window.setTimeout(() => setShowCoach(true), 3500);
      return () => clearTimeout(timer);
    } catch {
      return;
    }
  }, []);
  const finishCoach = () => {
    setShowCoach(false);
    try {
      localStorage.setItem('cm-onboarding-done', '1');
    } catch {
      /* 隐私模式下静默跳过 */
    }
  };
  const dimLeft = showCoach && coachStep !== 0;
  const dimRight = showCoach && coachStep !== 2;

  return (
    <div className="w-full max-w-4xl mx-auto grid gap-10 lg:grid-cols-[1fr_340px] items-center">
      {/* 左：空白画布上的唯一动作——连屿 LOGO + 圆形添加按钮。 */}
      <div className="flex flex-col items-center text-center gap-4 py-12">
        <img
          src="/brand/logo.svg"
          alt=""
          aria-hidden="true"
          className={`w-16 h-16 drop-shadow-[0_0_18px_rgba(91,140,255,0.35)] ${
            showCoach && coachStep !== 0 ? 'opacity-30 transition-opacity duration-300' : ''
          }`}
        />
        <div
          className={`text-[11px] font-mono font-semibold tracking-[0.18em] ${
            isDark ? 'text-sky-400' : 'text-sky-700'
          } ${showCoach && coachStep !== 0 ? 'opacity-30 transition-opacity duration-300' : ''}`}
        >
          {t('onboarding.brand')}
        </div>
        <div
          ref={addBtnRef}
          className={`rounded-full transition-shadow duration-300 ${
            showCoach && coachStep === 0
              ? 'ring-2 ring-sky-400 ring-offset-4 ring-offset-transparent shadow-[0_0_30px_rgba(91,140,255,0.45)]'
              : ''
          }`}
        >
        <button
          onClick={onAdd}
          aria-label={t('onboarding.addNetwork')}
          title={t('onboarding.addNetwork')}
          className={`group w-24 h-24 rounded-full border flex items-center justify-center transition-all duration-200 cursor-pointer ${
            isDark
              ? 'bg-slate-900/60 border-white/[0.08] hover:border-sky-500/50 hover:bg-sky-500/10'
              : 'bg-white/80 border-slate-200/80 hover:border-sky-500/50 hover:bg-sky-500/10'
          }`}
        >
          <Plus
            className="w-8 h-8 text-sky-500 transition-transform duration-200 group-hover:scale-110"
            strokeWidth={1.5}
          />
        </button>
        </div>
        <div className={`space-y-1.5 transition-opacity duration-300 ${showCoach ? 'invisible' : ''}`}>
          <div className={`text-sm font-semibold ${isDark ? 'text-slate-100' : 'text-slate-900'}`}>
            {t('onboarding.addNetwork')}
          </div>
          <p className={`text-xs leading-relaxed max-w-xs mx-auto ${textMuted}`}>
            {t('onboarding.subtitle')}
          </p>
        </div>
      </div>

      {/* 右：设置面板，默认展开（语言 → 主题 → 使用指引）。 */}
      <div
        ref={settingsRef}
        className={`rounded-2xl p-5 transition-shadow duration-300 ${cardClass} ${
          showCoach && coachStep === 2
            ? 'ring-2 ring-sky-400 shadow-[0_0_30px_rgba(91,140,255,0.45)]'
            : ''
        } ${dimRight ? 'opacity-40' : 'opacity-100'} transition-opacity duration-300`}
      >
        <SettingsPanel
          isDark={isDark}
          colorSchemePref={colorSchemePref}
          onChangeColorSchemePref={onChangeColorSchemePref}
        />
      </div>

      {/* 新手引导气泡：跟随当前步骤高亮目标，随时可跳过。 */}
      {showCoach && (
        <div
          className={`fixed z-50 ${
            coachStep === 2
              ? 'bottom-10 right-6 max-w-[320px]'
              : 'bottom-10 left-1/2 -translate-x-1/2 max-w-[300px]'
          }`}
          role="dialog"
          aria-label={t('coach.title')}
        >
          <div className={`rounded-2xl p-5 shadow-2xl ${cardClass} bg-opacity-95 backdrop-blur`}>
            <div className={`text-[11px] font-mono tracking-[0.18em] mb-1 ${isDark ? 'text-sky-400' : 'text-sky-700'}`}>
              {t('coach.title')}
            </div>
            <p className={`text-sm leading-relaxed mb-4 ${isDark ? 'text-slate-100' : 'text-slate-900'}`}>
              {coachStep === 0 ? t('coach.step1') : coachStep === 1 ? t('coach.step2') : t('coach.step3')}
            </p>
            <div className="flex items-center justify-between gap-3">
              <button
                onClick={finishCoach}
                className={`text-xs px-3 py-1.5 rounded-lg cursor-pointer ${isDark ? 'text-slate-400 hover:text-slate-200' : 'text-slate-500 hover:text-slate-700'}`}
              >
                {t('coach.skip')}
              </button>
              <div className="flex items-center gap-2">
                <span className="flex gap-1.5" aria-hidden="true">
                  {[0, 1, 2].map((i) => (
                    <span key={i} className={`w-1.5 h-1.5 rounded-full ${i === coachStep ? 'bg-sky-400' : isDark ? 'bg-slate-600' : 'bg-slate-300'}`} />
                  ))}
                </span>
                <button
                  onClick={() => (coachStep >= 2 ? finishCoach() : setCoachStep(coachStep + 1))}
                  className="text-xs font-medium px-4 py-1.5 rounded-lg bg-sky-500/90 hover:bg-sky-400 text-white cursor-pointer"
                >
                  {coachStep >= 2 ? t('coach.done') : t('coach.next')}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

/** 顶栏的多网络切换器：当前网络名 + 下拉列表 + 添加 / 移除。 */
export function RoomSwitcher({
  isDark,
  entries,
  activeId,
  onSelect,
  onAdd,
  onRemove,
}: {
  isDark: boolean;
  entries: KeyringEntry[];
  activeId: string | null;
  onSelect: (id: string) => void;
  onAdd: () => void;
  onRemove: (id: string) => void;
}) {
  const { t } = useLang();
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement | null>(null);
  const active = entries.find((e) => e.id === activeId) ?? null;

  useEffect(() => {
    if (!open) return;
    const onDocClick = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDocClick);
    return () => document.removeEventListener('mousedown', onDocClick);
  }, [open]);

  const chipClass = `flex items-center gap-1.5 max-w-[13rem] rounded-lg border px-2.5 py-1.5 text-xs cursor-pointer ${
    isDark
      ? 'bg-slate-900/80 border-white/10 text-slate-200 hover:border-sky-500/40'
      : 'bg-slate-100/90 border-slate-200/80 text-slate-700 hover:border-sky-500/40'
  }`;
  const menuClass = `absolute right-0 top-full mt-2 w-72 rounded-xl border shadow-xl z-50 overflow-hidden ${
    isDark ? 'bg-slate-900 border-white/10 text-slate-200' : 'bg-white border-slate-200 text-slate-900'
  }`;

  return (
    <div className="relative" ref={rootRef}>
      <button onClick={() => setOpen(!open)} className={chipClass} title={t('switcher.title')}>
        <KeyRound className="w-3.5 h-3.5 shrink-0 text-sky-500" />
        <span className="truncate">{active ? active.name : t('switcher.select')}</span>
        <ChevronDown className="w-3.5 h-3.5 shrink-0 opacity-70" />
      </button>
      {open && (
        <div className={menuClass}>
          <div className="max-h-72 overflow-y-auto">
            {entries.map((e) => (
              <div
                key={e.id}
                onClick={() => {
                  onSelect(e.id);
                  setOpen(false);
                }}
                className={`group flex items-center gap-2 px-3 py-2 text-xs cursor-pointer ${
                  e.id === activeId ? 'bg-sky-500/10' : 'hover:bg-sky-500/10'
                }`}
              >
                <span className="w-4 shrink-0">
                  {e.id === activeId && <Check className="w-3.5 h-3.5 text-sky-500" />}
                </span>
                <span className="truncate min-w-0 flex-1">{e.name}</span>
                <span className="shrink-0 font-mono text-[11px] opacity-60">
                  {e.baseUrl ? hostOf(e.baseUrl) : t('common.local')}
                </span>
                <button
                  onClick={(ev) => {
                    ev.stopPropagation();
                    onRemove(e.id);
                    setOpen(false);
                  }}
                  title={t('switcher.remove')}
                  aria-label={t('switcher.removeAria', { name: e.name })}
                  className="shrink-0 p-1 rounded opacity-0 group-hover:opacity-100 hover:text-red-500 cursor-pointer"
                >
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            ))}
          </div>
          <button
            onClick={() => {
              onAdd();
              setOpen(false);
            }}
            className={`flex items-center gap-2 w-full px-3 py-2.5 text-xs font-semibold border-t cursor-pointer ${
              isDark ? 'border-white/10 hover:bg-white/5 text-sky-400' : 'border-slate-200 hover:bg-slate-50 text-sky-700'
            }`}
          >
            <Plus className="w-3.5 h-3.5" />
            {t('switcher.add')}
          </button>
        </div>
      )}
    </div>
  );
}

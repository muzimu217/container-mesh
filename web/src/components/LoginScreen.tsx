// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 muzimu217

// 登录首屏：钥匙串为空且部署配置了面板登录时，整页即登录表单
// （左动作卡 + 右设置面板，骨架沿用 OnboardingRoom，语言/主题切换保留）。
//
// 服务端契约（与登录门服务端实现共用）：
//   GET  /api/login   探测。404 = 本部署未配置登录 → 宿主原地回落到
//                     「添加网络」首屏（未配置登录的部署首屏行为不变）。
//                     Go ServeMux 注册 "POST /api/login" 后对 GET 自动答
//                     405，同样算「已启用」。
//   POST /api/login   JSON { account?, password }。
//                     200 → onSuccess（宿主写入会话条目并接入）；
//                     401 → 账号或密码不正确；
//                     429 → 按 Retry-After 倒计时；
//                     404 → 同探测，未配置登录，回落。
//   POST /api/logout  结束会话（宿主的退出登录控件调用，不在本组件）。
//
// 请求一律相对路径 + credentials:'same-origin'：会话 cookie 只属于本源。

import { useEffect, useState } from 'react';
import { LogIn } from 'lucide-react';
import { retryDeadline, remainingSeconds } from '../data/panelRequest';
import { useLang } from '../i18n';
import { SettingsPanel } from './SettingsPanel';
import type { ColorSchemePreference } from './MinimalistProbeDashboard';

export function LoginScreen({
  isDark,
  colorSchemePref,
  onChangeColorSchemePref,
  onSuccess,
  onUnavailable,
}: {
  isDark: boolean;
  colorSchemePref: ColorSchemePreference;
  onChangeColorSchemePref: (pref: ColorSchemePreference) => void;
  /** 登录成功：宿主登记「本来源」会话条目并接入。 */
  onSuccess: () => void;
  /** 服务端答 404：未配置面板登录，宿主回落到添加网络首屏。 */
  onUnavailable: () => void;
}) {
  const { t } = useLang();
  const [account, setAccount] = useState('');
  const [password, setPassword] = useState('');
  const [formError, setFormError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);
  /** 429 限流的最早重试时刻（ms 时间戳）；null = 不在限流中。 */
  const [retryAt, setRetryAt] = useState<number | null>(null);
  const [retrySeconds, setRetrySeconds] = useState(0);

  const cardClass = isDark
    ? 'bg-slate-900/60 border border-white/[0.08]'
    : 'bg-white/80 border border-slate-200/80';
  const labelClass = `text-xs font-medium ${isDark ? 'text-slate-400' : 'text-slate-500'}`;
  const fieldClass = `w-full rounded-lg border px-3 py-2 text-sm placeholder:text-slate-400 focus:outline-none focus:border-sky-500 focus:ring-1 focus:ring-sky-500/40 ${
    isDark
      ? 'border-white/15 bg-slate-950 text-slate-100'
      : 'border-slate-300 bg-slate-50 text-slate-900'
  }`;
  const textMuted = isDark ? 'text-slate-400' : 'text-slate-500';

  // 首屏探测：未配置登录的部署（404）立刻回落，保证旧部署首屏不变。
  // 其余结果（405/429/…）与网络失败都保持登录页——失败在提交时如实报。
  useEffect(() => {
    const controller = new AbortController();
    fetch('/api/login', {
      method: 'GET',
      credentials: 'same-origin',
      cache: 'no-store',
      signal: controller.signal,
    })
      .then((res) => {
        if (res.status === 404) onUnavailable();
      })
      .catch(() => {
        /* 探测失败不改变首屏；提交时会给出真实错误。 */
      });
    return () => controller.abort();
  }, [onUnavailable]);

  // 限流倒计时：每秒刷新剩余秒数，到点自动解除。
  useEffect(() => {
    if (retryAt === null) return;
    const tick = () => setRetrySeconds(remainingSeconds(retryAt));
    tick();
    const timer = window.setInterval(() => {
      if (remainingSeconds(retryAt) <= 0) {
        setRetryAt(null);
        setRetrySeconds(0);
      } else {
        tick();
      }
    }, 1000);
    return () => window.clearInterval(timer);
  }, [retryAt]);

  const submit = () => {
    if (submitting) return;
    const trimmed = password;
    if (!trimmed) {
      setFormError(t('login.errPassword'));
      return;
    }
    if (retryAt !== null) return;
    setFormError(null);
    setSubmitting(true);
    // 账号选填：留空时不发 account 字段，服务端按默认账号校验。
    const body = account.trim()
      ? { account: account.trim(), password: trimmed }
      : { password: trimmed };
    void fetch('/api/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'same-origin',
      cache: 'no-store',
      body: JSON.stringify(body),
    })
      .then(async (res) => {
        if (res.ok) {
          onSuccess();
          return;
        }
        if (res.status === 401) {
          setFormError(t('login.errWrong'));
          return;
        }
        if (res.status === 429) {
          setRetryAt(retryDeadline(res.headers.get('Retry-After')));
          return;
        }
        if (res.status === 404) {
          // 提交兜底：探测漏掉的「未配置登录」在这里同样回落。
          onUnavailable();
          return;
        }
        setFormError(t('login.failed'));
      })
      .catch(() => {
        setFormError(t('login.errNetwork'));
      })
      .finally(() => {
        setSubmitting(false);
      });
  };

  return (
    <div className="w-full max-w-4xl mx-auto grid gap-10 lg:grid-cols-[1fr_340px] items-center">
      {/* 左：动作卡——登录表单。 */}
      <div className="flex flex-col items-center text-center gap-4 py-12">
        <h1
          className={`text-xl font-semibold ${
            isDark ? 'text-sky-400' : 'text-sky-700'
          }`}
        >
          {t('onboarding.brand')}
        </h1>
        <form
          className={`w-full max-w-xs rounded-2xl p-5 space-y-3.5 text-left ${cardClass}`}
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <div className="flex items-center gap-2">
            <LogIn
              className={`w-4 h-4 shrink-0 ${isDark ? 'text-sky-400' : 'text-sky-700'}`}
            />
            <div className={`text-sm font-semibold ${isDark ? 'text-slate-100' : 'text-slate-900'}`}>
              {t('login.title')}
            </div>
          </div>
          <div className="space-y-1.5">
            <div className="flex items-center justify-between">
              <label className={labelClass} htmlFor="login-account">
                {t('login.account')}
              </label>
              <span className={`text-[11px] ${isDark ? 'text-slate-500' : 'text-slate-400'}`}>
                {t('login.accountOptional')}
              </span>
            </div>
            <input
              id="login-account"
              value={account}
              onChange={(e) => setAccount(e.target.value)}
              className={fieldClass}
              autoComplete="username"
            />
          </div>
          <div className="space-y-1.5">
            <label className={labelClass} htmlFor="login-password">
              {t('login.password')}
            </label>
            <input
              id="login-password"
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              className={fieldClass}
              autoComplete="current-password"
              required
            />
          </div>
          {retryAt !== null ? (
            <div
              role="alert"
              className={`text-xs font-medium tabular-nums ${
                isDark ? 'text-amber-400' : 'text-amber-600'
              }`}
            >
              {t('login.rateLimited', { seconds: retrySeconds })}
            </div>
          ) : formError ? (
            <div
              role="alert"
              className={`text-xs font-medium ${isDark ? 'text-amber-400' : 'text-amber-600'}`}
            >
              {formError}
            </div>
          ) : null}
          <button
            type="submit"
            disabled={submitting || retryAt !== null}
            className="w-full rounded-lg bg-sky-600 hover:bg-sky-700 text-white text-sm font-semibold px-4 py-2 cursor-pointer disabled:cursor-wait disabled:opacity-60"
          >
            {submitting ? t('login.submitting') : t('login.submit')}
          </button>
          <p className={`text-[11px] leading-relaxed ${textMuted}`}>
            {t('login.hint')}
          </p>
        </form>
      </div>

      {/* 右：设置面板，默认展开（语言 → 主题 → 使用指引）。 */}
      <div className={`rounded-2xl p-5 ${cardClass}`}>
        <SettingsPanel
          isDark={isDark}
          colorSchemePref={colorSchemePref}
          onChangeColorSchemePref={onChangeColorSchemePref}
        />
      </div>
    </div>
  );
}

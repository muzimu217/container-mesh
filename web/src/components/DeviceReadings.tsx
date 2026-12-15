// SPDX-License-Identifier: AGPL-3.0-or-later
import { useEffect, useState } from 'react';
import { Check, CircleAlert, Clock3, Copy } from 'lucide-react';
import { useLang } from '../i18n';
import type { MeshMember } from '../data/meshSnapshots';
import { approximateTime } from '../data/flag';
import { SAMPLE_LIMIT, type RttHistory } from '../data/rtt';

export function LocalTime({ member, now }: { member: MeshMember; now: number }) {
  const { t } = useLang();
  const clock = approximateTime(member, now);
  if (!clock) return null;
  return (
    <span title={t('geo.estimate', clock)} className="inline-flex items-center gap-1 whitespace-nowrap tabular-nums">
      <Clock3 size={12} />{t('geo.time', clock)}
    </span>
  );
}

export function RttSparkline({ member, history }: { member: MeshMember; history: RttHistory }) {
  const { t, lang } = useLang();
  const samples = history.get(member.device_id)?.micros ?? [];
  const latest = samples.at(-1);
  const format = (us: number) => `${(us / 1000).toLocaleString(lang, { maximumFractionDigits: 3 })} ms`;
  const label = t('rtt.session', { count: samples.length });
  if (!latest) return <span className="text-xs opacity-75">{t('rtt.empty')}</span>;
  const min = Math.min(...samples), max = Math.max(...samples);
  const y = (v: number) => min === max ? 16 : 28 - (v - min) * 24 / (max - min);
  const points = samples.map((v, i) => `${4 + 120 * i / Math.max(1, samples.length - 1)},${y(v)}`).join(' ');
  const hint = t('rtt.range', { min: format(min), max: format(max), limit: SAMPLE_LIMIT });
  return (
    <div title={hint} className="flex items-center justify-between gap-2 text-left tabular-nums">
      <div>
        <div className="text-sm font-semibold">{t('rtt.last', { value: format(latest) })}</div>
        <div className="text-[11px] opacity-80">{label}</div>
      </div>
      <svg viewBox="0 0 128 32" role="img" aria-label={`${label} · ${hint}`} className="w-32 max-w-[42%] h-8 text-sky-500">
        {samples.length > 1 && <polyline points={points} stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round" fill="none" />}
        <circle cx={samples.length === 1 ? 4 : 124} cy={y(latest)} r="3" fill="currentColor" />
      </svg>
    </div>
  );
}

export function CopyValue({ value, kind }: { value: string; kind: 'id' | 'endpoint' }) {
  const { t } = useLang();
  const [result, setResult] = useState<'success' | 'error' | null>(null);
  useEffect(() => {
    if (!result) return;
    const timer = setTimeout(() => setResult(null), 2200);
    return () => clearTimeout(timer);
  }, [result]);
  async function copy() {
    try {
      if (navigator.clipboard?.writeText) await navigator.clipboard.writeText(value);
      else {
        // Local HTTP deployments may not have the secure-context Clipboard API.
        const input = document.createElement('textarea');
        input.value = value;
        input.style.cssText = 'position:fixed;opacity:0;top:0;left:0';
        document.body.append(input);
        try {
          input.select();
          if (!document.execCommand('copy')) throw new Error();
        } finally { input.remove(); }
      }
      setResult('success');
    } catch { setResult('error'); }
  }
  const Icon = result === 'success' ? Check : result === 'error' ? CircleAlert : Copy;
  const label = t(`copy.${result ?? kind}`);
  return (
    <button type="button" onClick={copy} title={label} aria-label={label}
      className="flex min-w-0 items-center gap-2 py-1 text-xs cursor-pointer hover:text-sky-500 focus-visible:text-sky-500">
      <span className="truncate font-mono" title={value}>{value}</span>
      <Icon size={14} className={`shrink-0 ${result === 'success' ? 'text-emerald-500' : result ? 'text-rose-500' : ''}`} />
      <span role="status" className={result === 'error' ? 'text-rose-500' : 'sr-only'}>{result && label}</span>
    </button>
  );
}

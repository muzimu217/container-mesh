import type { MeshMember } from '../data/meshSnapshots';
import { useLang } from '../i18n';

const square = 'rounded-[1px]';
const circle = 'rounded-full';
const online = 'bg-emerald-500';
const offline = 'bg-slate-400';

export function MemberStatus({ member, compact = false }: {
  member: Pick<MeshMember, 'is_anchor' | 'online'>;
  compact?: boolean;
}) {
  const { t } = useLang();
  const status = t(member.online ? 'status.online' : 'status.offline');
  const label = `${t(member.is_anchor ? 'status.anchor' : 'status.member')} · ${status}`;
  return (
    <span className="inline-flex items-center gap-1.5 shrink-0" title={label} role="img" aria-label={label}>
      <span className={`size-2 shrink-0 ${member.is_anchor ? square : circle} ${member.online ? online : offline}`} />
      {!compact && status}
    </span>
  );
}

export function MemberLegend() {
  const { t } = useLang();
  return (
    <div role="group" aria-label={t('status.legend')} className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] font-medium">
      <span className="inline-flex items-center gap-1"><i className={`size-2 border border-current ${square}`} />{t('status.anchor')}</span>
      <span className="inline-flex items-center gap-1"><i className={`size-2 border border-current ${circle}`} />{t('status.member')}</span>
      <span className="inline-flex items-center gap-1"><i className={`size-2 ${online}`} />{t('status.online')}</span>
      <span className="inline-flex items-center gap-1"><i className={`size-2 ${offline}`} />{t('status.offline')}</span>
    </div>
  );
}

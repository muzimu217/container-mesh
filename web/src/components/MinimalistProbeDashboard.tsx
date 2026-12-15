import React, { useState, useEffect } from 'react';
import { MeshApiResponse, MeshMember } from '../data/meshSnapshots';
import { memberDisplayName } from '../data/liveMesh';
import { useLang } from '../i18n';
import { MemberLegend, MemberStatus } from './MemberStatus';
import { CopyValue, LocalTime, RttSparkline } from './DeviceReadings';
import { cityLabel } from '../data/flag';
import type { RttHistory } from '../data/rtt';
import {
  Search,
  Globe,
  ChevronDown,
  ChevronUp,
  CheckCircle2,
  AlertTriangle,
  Sliders,
  X,
  Layers,
  LayoutGrid,
  List,
  ArrowUp,
  ArrowDown,
  Radio,
} from 'lucide-react';

export type ColorSchemePreference = 'light' | 'dark' | 'system';

interface MinimalistProbeDashboardProps {
  history: RttHistory;
  meshData: MeshApiResponse;
  selectedTeamId?: string | null;
  onSelectTeam?: (teamId: string | null) => void;
  selectedZoneId: string | null;
  selectedDeviceId: string | null;
  onSelectZone: (zoneId: string | null) => void;
  onSelectDevice: (deviceId: string | null) => void;
  onSwitchTo3DCockpit: (zoneId?: string | null, deviceId?: string | null) => void;
  colorSchemePref?: ColorSchemePreference;
  resolvedDark?: boolean;
  onChangeColorSchemePref?: (pref: ColorSchemePreference) => void;
  ambientIntensity?: number;
  onChangeAmbientIntensity?: (val: number) => void;
}

type ProbeLayoutMode = 'grid' | 'list';

interface NodeRuntimeTelemetry {
  netUpMbps?: number;
  netDownMbps?: number;
  trafficUpGb?: number;
  trafficDownGb?: number;
}

export const MinimalistProbeDashboard: React.FC<MinimalistProbeDashboardProps> = ({
  history,
  meshData,
  selectedTeamId = null,
  onSelectTeam,
  selectedZoneId,
  selectedDeviceId,
  onSelectZone,
  onSelectDevice,
  onSwitchTo3DCockpit,
  colorSchemePref = 'dark',
  resolvedDark = true,
  onChangeColorSchemePref,
  ambientIntensity = 75,
  onChangeAmbientIntensity,
}) => {
  const { t: translate } = useLang();
  const NOT_COLLECTED = translate('dash.unmeasured');
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 10000);
    return () => window.clearInterval(timer);
  }, []);
  const [layoutMode, setLayoutMode] = useState<ProbeLayoutMode>('grid');
  // Empty, and it stays empty: cmesh collects no runtime telemetry, so there
  // is nothing to stream. The control that used to animate this is gone.
  const [telemetryMap] = useState<Record<string, NodeRuntimeTelemetry>>({});

  // Filters & collapsible sections
  const [searchQuery, setSearchQuery] = useState<string>('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'online' | 'offline' | 'no_endpoint'>(
    'all'
  );
  // Team (用户组) filter: 'all' | '__unassigned__' | a single TeamID.
  // Session-persistent: the choice survives a re-mount within this tab.
  const [teamFilter, setTeamFilter] = useState<string>(() => {
    try {
      return window.sessionStorage.getItem('cmesh.teamfilter') || 'all';
    } catch {
      return 'all';
    }
  });
  const changeTeamFilter = (next: string) => {
    setTeamFilter(next);
    try {
      window.sessionStorage.setItem('cmesh.teamfilter', next);
    } catch {
      /* private mode: the filter simply does not persist */
    }
    onSelectTeam?.(next === 'all' ? null : next);
  };
  // Keep the local filter in sync when the parent drives it (cockpit
  // switch passes the selection along).
  useEffect(() => {
    if (selectedTeamId === undefined || selectedTeamId === null) return;
    setTeamFilter(selectedTeamId);
  }, [selectedTeamId]);
  const [showTopologyStrip, setShowTopologyStrip] = useState<boolean>(false);
  const [showConfigAccordion, setShowConfigAccordion] = useState<boolean>(false);
  const [showDiagnosticsAccordion, setShowDiagnosticsAccordion] = useState<boolean>(false);
  const onlineMembers = meshData.members.filter((m) => m.online);
  const offlineMembers = meshData.members.filter((m) => !m.online);
  const onlineCount = onlineMembers.length;
  const memberCount = meshData.members.length;
  const onlineRate = memberCount === 0 ? null : Math.round((onlineCount / memberCount) * 100);
  const directMembers = meshData.members.filter((m) => m.online && m.transport === 'direct');
  const noEndpointMembers = meshData.members.filter((m) => m.endpoints.length === 0);
  const anchorNode = meshData.members.find((m) => m.is_anchor);

  const selectedDevice = meshData.members.find((m) => m.device_id === selectedDeviceId) || null;

  const telemetryMembers = meshData.members.filter((m) => {
    const t = telemetryMap[m.device_id];
    return t?.netUpMbps != null && t.netDownMbps != null;
  });
  const telemetryTrafficMembers = meshData.members.filter((m) => {
    const t = telemetryMap[m.device_id];
    return t?.trafficUpGb != null && t.trafficDownGb != null;
  });
  const totalUpMbps = telemetryMembers.length === onlineMembers.length
    ? telemetryMembers.reduce((acc, m) => acc + (telemetryMap[m.device_id]?.netUpMbps ?? 0), 0)
    : null;
  const totalDownMbps = telemetryMembers.length === onlineMembers.length
    ? telemetryMembers.reduce((acc, m) => acc + (telemetryMap[m.device_id]?.netDownMbps ?? 0), 0)
    : null;
  const totalTrafficUpGb = telemetryTrafficMembers.length === meshData.members.length
    ? telemetryTrafficMembers.reduce((acc, m) => acc + (telemetryMap[m.device_id]?.trafficUpGb ?? 0), 0)
    : null;
  const totalTrafficDownGb = telemetryTrafficMembers.length === meshData.members.length
    ? telemetryTrafficMembers.reduce((acc, m) => acc + (telemetryMap[m.device_id]?.trafficDownGb ?? 0), 0)
    : null;

  const filteredMembers = meshData.members.filter((m) => {
    if (selectedZoneId && m.zone_id !== selectedZoneId) return false;
    // Team filter: 'all' | 未归属 (empty team_id) | a single TeamID.
    if (teamFilter === '__unassigned__' && m.team_id) return false;
    if (teamFilter !== 'all' && teamFilter !== '__unassigned__' && m.team_id !== teamFilter) return false;
    if (statusFilter === 'online' && !m.online) return false;
    if (statusFilter === 'offline' && m.online) return false;
    if (statusFilter === 'no_endpoint' && m.endpoints.length > 0) return false;

    if (searchQuery.trim()) {
      const q = searchQuery.toLowerCase();
      const matchName = memberDisplayName(m).toLowerCase().includes(q);
      const matchAlias = (m.alias || '').toLowerCase().includes(q);
      const matchCity = m.geo_city.toLowerCase().includes(q);
      const matchId = m.device_id.toLowerCase().includes(q);
      const matchEp = m.endpoints.some((ep) => ep.toLowerCase().includes(q));
      return matchName || matchAlias || matchCity || matchId || matchEp;
    }
    return true;
  });

  const isDark = resolvedDark;

  // Unified Edge-Lit Glassmorphism tokens (Light Glass vs Dark Glass)
  const wrapperClass = isDark
    ? 'bg-gradient-to-br from-[#060A12] via-[#0B1324] to-[#0E172E] text-slate-100 border border-white/[0.12] shadow-2xl'
    : 'bg-gradient-to-br from-[#E6EFF8] via-[#EDF4FB] to-[#E2ECF7] text-slate-900 border border-white/90 shadow-xl';

  const cardClass = isDark ? 'cmesh-glass-card-dark' : 'cmesh-glass-card-light';
  const subtleBgClass = isDark ? 'cmesh-glass-sub-dark' : 'cmesh-glass-sub-light';

  const textMutedClass = isDark ? 'text-slate-400' : 'text-slate-500';
  const textPrimaryClass = isDark ? 'text-slate-100' : 'text-slate-900';
  const dividerClass = isDark ? 'border-white/[0.09]' : 'border-slate-300/60';

  const teamLabelOf = (m: MeshMember): string =>
    m.team_name || m.team_id || translate('dash.unassigned');


  const normalizedIntensity = Math.max(0, Math.min(1, ambientIntensity / 100));
  const speedMultiplier = Math.max(0.25, 0.4 + normalizedIntensity * 1.1);

  return (
    <div
      style={
        {
          '--cmesh-orb-intensity': normalizedIntensity,
          '--cmesh-orb-speed': speedMultiplier,
        } as React.CSSProperties
      }
      className={`rounded-2xl p-4 sm:p-5 space-y-5 transition-all duration-500 relative overflow-hidden ${wrapperClass}`}
    >
      {/* ================= FLUID DYNAMIC GLASSMORPHISM AMBIENT BACKGROUND ================= */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 overflow-hidden z-0"
      >
        {/* Semi-transparent flowing gradient layer */}
        <div
          className={`absolute inset-0 transition-opacity duration-500 ${
            isDark ? 'cmesh-fluid-gradient-dark' : 'cmesh-fluid-gradient-light'
          }`}
          style={{
            opacity: Math.max(0.25, normalizedIntensity),
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />

        {/* Subtle Precision Coordinate Grid Overlay */}
        <div
          className="absolute inset-0 opacity-25"
          style={{
            backgroundImage: isDark
              ? 'radial-gradient(rgba(148, 163, 184, 0.22) 1px, transparent 1px)'
              : 'radial-gradient(rgba(71, 85, 105, 0.16) 1px, transparent 1px)',
            backgroundSize: '24px 24px',
          }}
        />

        {/* Fluid Orb A: Top-Left Cyan/Sky Stream */}
        <div
          className={`cmesh-orb cmesh-orb-a -top-28 -left-20 w-[440px] h-[440px] blur-3xl ${
            isDark ? 'bg-sky-500/28' : 'bg-sky-400/38'
          }`}
          style={{
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />

        {/* Fluid Orb B: Center-Right Emerald/Teal Stream */}
        <div
          className={`cmesh-orb cmesh-orb-b top-1/4 -right-24 w-[420px] h-[420px] blur-3xl ${
            isDark ? 'bg-emerald-500/22' : 'bg-teal-300/38'
          }`}
          style={{
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />

        {/* Fluid Orb C: Bottom-Center Indigo/Blue Stream */}
        <div
          className={`cmesh-orb cmesh-orb-c -bottom-32 left-1/3 w-[480px] h-[480px] blur-3xl ${
            isDark ? 'bg-indigo-500/25' : 'bg-indigo-300/34'
          }`}
          style={{
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />

        {/* Fluid Orb D: Center-Left Deep Geek Cyan Pulse */}
        <div
          className={`cmesh-orb cmesh-orb-d top-1/2 left-1/4 w-[360px] h-[360px] blur-3xl ${
            isDark ? 'bg-cyan-500/18' : 'bg-cyan-300/30'
          }`}
          style={{
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />
      </div>

      <div className="relative z-10 space-y-5">
        {/* ================= TOP CONTROL BAR: STREAM STATUS, VIEW LAYOUT & LIGHT/DARK/AUTO GLASS SWITCHER ================= */}
        <div
          className={`p-3.5 rounded-xl flex flex-wrap items-center justify-between gap-3 ${cardClass}`}
        >
          {/* Top-Left: Stream Title (intensity slider moved to header settings; theme switch deduped to header icon) */}
          <div className="flex flex-wrap items-center gap-2.5">
            <div className="flex items-center gap-2">
              <Radio className={`w-4 h-4 ${textMutedClass}`} />
              <span className={`text-xs font-bold tracking-tight ${textPrimaryClass}`}>
                {translate('dash.title')}
              </span>
            </div>

            <span className={textMutedClass}>·</span>

            {/* The "实时流推送 (1.5s)" toggle is gone with the fabricated
                telemetry it animated: there is no stream to enable. */}
            <span
              className={`px-2.5 py-1 rounded-lg text-[11px] font-mono border ${subtleBgClass} ${textMutedClass}`}
              title={translate('dash.runtimeHint')}
            >
              ○ {translate('dash.runtime')}
            </span>
          </div>

          {/* Top-Right: Grid/Stream List Switcher (theme + intensity live in the page header) */}
          <div className="flex items-center gap-2">
            <div className={`flex items-center gap-1 p-1 rounded-xl text-xs ${subtleBgClass}`}>
              <button
                onClick={() => setLayoutMode('grid')}
                className={`px-2.5 py-1 rounded-lg font-medium flex items-center gap-1 transition-all cursor-pointer ${
                  layoutMode === 'grid'
                    ? isDark
                      ? 'bg-slate-800/90 text-white shadow-xs font-semibold'
                      : 'bg-white text-slate-900 shadow-xs font-semibold'
                    : textMutedClass
                }`}
              >
                <LayoutGrid className="w-3.5 h-3.5" />
                <span>{translate('dash.grid')}</span>
              </button>
              <button
                onClick={() => setLayoutMode('list')}
                className={`px-2.5 py-1 rounded-lg font-medium flex items-center gap-1 transition-all cursor-pointer ${
                  layoutMode === 'list'
                    ? isDark
                      ? 'bg-slate-800/90 text-white shadow-xs font-semibold'
                      : 'bg-white text-slate-900 shadow-xs font-semibold'
                    : textMutedClass
                }`}
              >
                <List className="w-3.5 h-3.5" />
                <span>{translate('dash.list')}</span>
              </button>
            </div>
          </div>
        </div>

        {/* ================= 1. BENTO HERO STATS (顶部全局概览区 — 4 大毛玻璃指标卡) ================= */}
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3.5">
          {/* Hero Stat 1: Total & Online Nodes */}
          <div className={`p-4 rounded-xl flex flex-col justify-between ${cardClass}`}>
            <div className="flex items-center justify-between text-xs">
              <span className={textMutedClass}>{translate('skeleton.slot1')}</span>
              <span
                className={`font-mono text-[11px] font-semibold tabular-nums ${
                  isDark ? 'text-emerald-400' : 'text-emerald-700'
                }`}
              >
                ● {onlineRate == null ? translate('dash.unsynced') : `${onlineRate}%`}
              </span>
            </div>
            <div className="mt-2.5 flex items-baseline justify-between">
              <div className="flex items-baseline gap-1.5 font-mono tabular-nums">
                <span className={`text-3xl font-bold ${textPrimaryClass}`}>
                  {onlineMembers.length}
                </span>
                <span className={`text-base ${textMutedClass}`}>
                  / {meshData.members.length}
                </span>
              </div>
              <div className="text-xs font-mono tabular-nums flex items-center gap-2">
                <span className={isDark ? 'text-emerald-400' : 'text-emerald-700 font-semibold'}>
                  {onlineMembers.length} {translate('status.online')}
                </span>
                <span className={textMutedClass}>·</span>
                <span className={textMutedClass}>{offlineMembers.length} {translate('status.offline')}</span>
              </div>
            </div>
            <div className="mt-3 h-1.5 w-full rounded-full overflow-hidden flex bg-slate-500/20">
              <div
                className="bg-emerald-500 transition-all duration-500"
                                style={{ width: `${onlineRate ?? 0}%` }}
              />
            </div>
          </div>

          {/* Hero Stat 2: Real-Time Up/Down Bandwidth */}
          <div
            className={`p-4 rounded-xl flex flex-col justify-between ${cardClass}`}

          >
            <div className="flex items-center justify-between text-xs">
              <span className={textMutedClass}>{translate('skeleton.slot2')}</span>
            </div>
            <div className="mt-2 grid grid-cols-2 gap-2 font-mono tabular-nums">
              <div>
                <div
                  className={`text-[11px] flex items-center gap-0.5 ${
                    isDark ? 'text-sky-400' : 'text-sky-700 font-medium'
                  }`}
                >
                  <ArrowUp className="w-3 h-3" />
                  <span>{translate('dash.out')}</span>
                </div>
                <div className={`text-xl font-bold mt-0.5 ${textPrimaryClass}`}>
                  {/* ★ THE RENDER POINT.
                      The aggregate above is the sum over the members that
                      REPORTED a rate. When nobody reported, that sum is a
                      zero over an empty set — a number that was never
                      measured, and printing it would claim we measured an
                      idle link. So the card says 未采集, and the unit
                      stays away from a word: a unit next to 未采集 is the
                      same lie in a smaller font. */}
                  {telemetryMembers.length === 0 || totalUpMbps == null
                    ? NOT_COLLECTED
                    : totalUpMbps.toFixed(1)}{' '}
                  {telemetryMembers.length > 0 && totalUpMbps != null && (
                    <span className={`text-xs font-normal ${textMutedClass}`}>MB/s</span>
                  )}
                </div>
              </div>
              <div>
                <div
                  className={`text-[11px] flex items-center gap-0.5 ${
                    isDark ? 'text-emerald-400' : 'text-emerald-700 font-medium'
                  }`}
                >
                  <ArrowDown className="w-3 h-3" />
                  <span>{translate('dash.in')}</span>
                </div>
                <div className={`text-xl font-bold mt-0.5 ${textPrimaryClass}`}>
                  {/* The same guard, the same reason: a rate nobody reported
                      is not a rate of zero. */}
                  {telemetryMembers.length === 0 || totalDownMbps == null
                    ? NOT_COLLECTED
                    : totalDownMbps.toFixed(1)}{' '}
                  {telemetryMembers.length > 0 && totalDownMbps != null && (
                    <span className={`text-xs font-normal ${textMutedClass}`}>MB/s</span>
                  )}
                </div>
              </div>
            </div>
          </div>

          {/* Hero Stat 3: Cumulative Monthly Traffic & P2P Ratio */}
          <div className={`p-4 rounded-xl flex flex-col justify-between ${cardClass}`}>
            <div className="flex items-center justify-between text-xs">
              <span className={textMutedClass}>{translate('skeleton.slot3')}</span>
              <span
                className={`font-mono text-[11px] font-semibold tabular-nums ${
                  isDark ? 'text-sky-400' : 'text-sky-700'
                }`}
              >
                {directMembers.length} {translate('detail.direct')} / {noEndpointMembers.length} {translate('dash.noEndpoint')}
              </span>
            </div>
            <div className="mt-2 flex items-baseline gap-2 font-mono tabular-nums">
              <span className={`text-2xl font-bold ${textPrimaryClass}`}>
                {totalTrafficUpGb == null || totalTrafficDownGb == null
                  ? NOT_COLLECTED
                  : `${((totalTrafficUpGb + totalTrafficDownGb) / 1024).toFixed(2)} TB`}
              </span>
              <span className={`text-xs ${textMutedClass}`}>{translate('dash.total')}</span>
            </div>
            <div
              className={`mt-2 text-[11px] font-mono tabular-nums flex items-center justify-between ${textMutedClass}`}
            >
              <span>↑ {translate('dash.out')} {totalTrafficUpGb == null ? NOT_COLLECTED : `${(totalTrafficUpGb / 1024).toFixed(2)} TB`}</span>
              <span>↓ {translate('dash.in')} {totalTrafficDownGb == null ? NOT_COLLECTED : `${(totalTrafficDownGb / 1024).toFixed(2)} TB`}</span>
            </div>
          </div>

          {/* Hero Stat 4: Self-Hosted Anchor & 3D Cockpit Jump */}
          <div className={`p-4 rounded-xl flex flex-col justify-between ${cardClass}`}>
            <div className="flex items-center justify-between text-xs">
              <span className={textMutedClass}>{translate('skeleton.slot4')}</span>
              <span
                className={`font-mono text-[11px] font-semibold ${
                  meshData.is_cached
                    ? isDark
                      ? 'text-amber-400'
                      : 'text-amber-700'
                    : isDark
                    ? 'text-emerald-400'
                    : 'text-emerald-700'
                }`}
              >
                {translate(meshData.is_cached ? 'status.cached' : 'status.live')}
              </span>
            </div>
            <div className={`mt-2 font-mono text-sm font-bold truncate ${textPrimaryClass}`}>
              {/* The fallbacks here used to be 'anchor-hk-01' and
                  '203.0.113.10:41820' — a device name and a public address that
                  belong to nobody. When the roster has no anchor, say so. */}
              {anchorNode && <MemberStatus member={anchorNode} compact />}{' '}
              {anchorNode ? memberDisplayName(anchorNode) : translate('dash.noAnchor')}
              {anchorNode?.geo_city ? ` (${cityLabel(anchorNode, translate)})` : ''}
            </div>
            <div className="mt-2.5 flex items-center justify-between gap-2">
              <span className={`text-[11px] font-mono tabular-nums truncate ${textMutedClass}`}>
                {anchorNode ? anchorNode.endpoints[0] || translate('status.noEndpoint') : '—'}
              </span>
              <button
                onClick={() => onSwitchTo3DCockpit(selectedZoneId, selectedDeviceId)}
                className="px-2.5 py-1 bg-sky-600 hover:bg-sky-500 text-white rounded-lg text-xs font-medium flex items-center gap-1 transition-colors cursor-pointer shrink-0 shadow-xs"
              >
                <Globe className="w-3.5 h-3.5" />
                <span>{translate('dash.map')}</span>
              </button>
            </div>
          </div>
        </div>

        {/* ================= TEAM (用户组) FILTER & SUMMARY CARDS ================= */}
        {(meshData.teams?.length ?? 0) > 0 && (
          <div className={`p-3 rounded-xl space-y-3 ${cardClass}`}>
            <div className="flex flex-wrap items-center gap-1.5 text-xs">
              <span className={`font-mono text-[11px] tracking-wider mr-1 ${textMutedClass}`}>{translate('dash.team')}</span>
              {[
                { key: 'all', label: translate('dash.teams'), unassigned: false },
                { key: '__unassigned__', label: translate('dash.unassigned'), unassigned: true },
              ].map((opt) => {
                const row = meshData.teams?.find((t) => (opt.unassigned ? t.unassigned : false));
                const count = opt.unassigned
                  ? (row?.registered ?? meshData.members.filter((m) => !m.team_id).length)
                  : meshData.members.length;
                return (
                  <button
                    key={opt.key}
                    onClick={() => changeTeamFilter(opt.key)}
                    className={`px-3 py-1.5 rounded-lg font-medium transition-colors cursor-pointer ${
                      teamFilter === opt.key
                        ? 'bg-sky-600 text-white shadow-xs'
                        : `${textMutedClass} hover:${textPrimaryClass}`
                    }`}
                  >
                    {opt.label} ({count})
                  </button>
                );
              })}
              {(meshData.teams ?? [])
                .filter((t) => !t.unassigned)
                .map((t) => (
                  <button
                    key={t.team_id}
                    onClick={() => changeTeamFilter(teamFilter === t.team_id ? 'all' : t.team_id)}
                    className={`px-3 py-1.5 rounded-lg font-medium transition-colors cursor-pointer ${
                      teamFilter === t.team_id
                        ? 'bg-sky-600 text-white shadow-xs'
                        : `${textMutedClass} hover:${textPrimaryClass}`
                    }`}
                  >
                    <span>{t.team_name || t.team_id}</span>
                    <span className="font-mono text-[11px] opacity-75"> ({t.registered})</span>
                  </button>
                ))}
            </div>
            {/* Summary cards: every number comes from /api/mesh's teams[] —
                口径 fixed server-side: registered = online + offline. */}
            <div className="grid grid-cols-2 sm:grid-cols-3 xl:grid-cols-4 gap-2">
              {(meshData.teams ?? [])
                .filter((t) => teamFilter === 'all' || teamFilter === '__unassigned__' ? true : t.team_id === teamFilter || t.unassigned)
                .map((t) => (
                  <button
                    key={t.unassigned ? '__unassigned__' : t.team_id}
                    onClick={() => changeTeamFilter(t.unassigned ? '__unassigned__' : t.team_id)}
                    className={`text-left p-2.5 rounded-lg border transition-colors cursor-pointer ${subtleBgClass} ${
                      teamFilter === (t.unassigned ? '__unassigned__' : t.team_id)
                        ? 'border-sky-500/60'
                        : 'border-transparent'
                    }`}
                  >
                    <div className={`text-[11px] font-semibold truncate ${textPrimaryClass}`}>
                      {t.unassigned ? translate('dash.unassigned') : t.team_name || t.team_id}
                    </div>
                    <div className={`mt-1 flex items-baseline gap-2 text-xs ${textMutedClass}`}>
                      <span className="font-mono tabular-nums">{translate('detail.registered')} {t.registered}</span>
                      <span className="font-mono tabular-nums text-emerald-500">{translate('status.online')} {t.online}</span>
                      <span className="font-mono tabular-nums text-slate-500">{translate('status.offline')} {t.offline}</span>
                    </div>
                    {t.geo_summary ? (
                      <div className={`mt-1 text-[10px] truncate ${textMutedClass}`}>{t.geo_summary}</div>
                    ) : null}
                  </button>
                ))}
            </div>
          </div>
        )}

        {/* ================= FILTER & ZONE GROUPING BAR ================= */}
        <div
          className={`p-3 rounded-xl flex flex-col lg:flex-row lg:items-center justify-between gap-3 ${cardClass}`}
        >
          {/* Left: Zone Group Tabs */}
          <div className="flex flex-wrap items-center gap-1.5 text-xs">
            <button
              onClick={() => {
                onSelectZone(null);
                onSelectDevice(null);
              }}
              className={`px-3 py-1.5 rounded-lg font-medium transition-colors cursor-pointer ${
                !selectedZoneId
                  ? 'bg-sky-600 text-white shadow-xs'
                  : `${textMutedClass} hover:${textPrimaryClass}`
              }`}
            >
              {translate('dash.zones')} ({meshData.members.length})
            </button>
            {meshData.zones.map((z) => {
              const zCount = meshData.members.filter((m) => m.zone_id === z.zone_id).length;
              const isAct = selectedZoneId === z.zone_id;
              return (
                <button
                  key={z.zone_id}
                  onClick={() => {
                    onSelectZone(isAct ? null : z.zone_id);
                    onSelectDevice(null);
                  }}
                  className={`px-3 py-1.5 rounded-lg font-medium transition-colors cursor-pointer flex items-center gap-1.5 ${
                    isAct
                      ? 'bg-sky-600 text-white shadow-xs'
                      : `${textMutedClass} hover:${textPrimaryClass}`
                  }`}
                >
                  <span>{z.zone_name}</span>
                  <span className="font-mono text-[11px] opacity-75">({zCount})</span>
                </button>
              );
            })}
          </div>

          {/* Right: Status Filter + Search + 2D Topology Toggle */}
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative">
              <Search
                className={`w-3.5 h-3.5 absolute left-2.5 top-1/2 -translate-y-1/2 ${textMutedClass}`}
              />
              <input
                type="text"
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder={translate('dash.search')}
                className={`pl-8 pr-3 py-1 text-xs rounded-lg border font-mono focus:outline-none focus:border-sky-500 w-44 ${
                  isDark
                    ? 'bg-slate-900/60 border-white/15 text-slate-100 placeholder:text-slate-400'
                    : 'bg-white/75 border-white/90 text-slate-900 placeholder:text-slate-400'
                }`}
              />
            </div>

            <div className={`flex items-center gap-1 p-1 rounded-lg text-xs ${subtleBgClass}`}>
              {(
                [
                  { key: 'all', label: translate('dash.all') },
                  { key: 'online', label: translate('status.online') },
                  { key: 'offline', label: translate('status.offline') },
                  { key: 'no_endpoint', label: translate('dash.noEndpoint') },
                ] as const
              ).map((tab) => (
                <button
                  key={tab.key}
                  onClick={() => setStatusFilter(tab.key)}
                  className={`px-2 py-0.5 rounded-md font-medium transition-colors cursor-pointer ${
                    statusFilter === tab.key
                      ? isDark
                        ? 'bg-slate-800 text-white shadow-2xs'
                        : 'bg-white text-slate-900 shadow-2xs font-semibold'
                      : textMutedClass
                  }`}
                >
                  {tab.label}
                </button>
              ))}
            </div>

            <button
              onClick={() => setShowTopologyStrip(!showTopologyStrip)}
              className={`px-2.5 py-1 rounded-lg text-xs font-medium transition-colors cursor-pointer ${subtleBgClass} ${textMutedClass} hover:${textPrimaryClass}`}
            >
              {showTopologyStrip ? translate('dash.hide2d') : translate('dash.show2d')}
            </button>
          </div>
        </div>

        {/* Optional Collapsible 2D Schematic Topology Strip */}
        {showTopologyStrip && (
          <div className={`p-4 rounded-xl ${cardClass}`}>
            <div
              className={`flex flex-wrap items-center justify-between gap-2 pb-3 border-b text-xs ${dividerClass}`}
            >
              <div className="flex items-center gap-2">
                <Layers className="w-4 h-4 text-sky-500" />
                <span
                  className={`font-semibold ${textPrimaryClass} cursor-help`}
                  title={translate('dash.details')}
                >
                  {translate('dash.topology')}
                </span>
              </div>
              <div
                className={`flex flex-wrap items-center gap-4 text-[11px] font-mono ${textMutedClass}`}
              >
                <MemberLegend />
              </div>
            </div>
            <div className="mt-3 grid grid-cols-1 md:grid-cols-5 gap-2.5">
              {meshData.members.map((m) => {
                const isSel = selectedDeviceId === m.device_id;
                return (
                  <button
                    key={m.device_id}
                    onClick={() => {
                      onSelectZone(m.zone_id);
                      onSelectDevice(isSel ? null : m.device_id);
                    }}
                    className={`p-3 rounded-lg text-left transition-all cursor-pointer ${
                      isSel
                        ? 'border border-sky-500 ring-2 ring-sky-500/30 bg-sky-500/10'
                        : `${subtleBgClass} hover:border-sky-500/40`
                    }`}
                  >
                    <div className="flex items-center justify-between text-xs font-mono">
                      <span className={`font-bold truncate ${textPrimaryClass}`}>
                        {memberDisplayName(m)}
                      </span>
                      <MemberStatus member={m} compact />
                    </div>
                    <div className={`text-[11px] font-mono mt-1 truncate ${textMutedClass}`}>
                      {cityLabel(m, translate)} · {m.endpoints[0] || translate('status.noEndpoint')}
                    </div>
                  </button>
                );
              })}
            </div>
          </div>
        )}

        <div className="flex flex-col-reverse xl:flex-row items-start gap-5">
          <div className="min-w-0 w-full flex-1">
            {filteredMembers.length === 0 ? (
              <p className={`p-6 text-center text-sm ${textMutedClass}`}>{translate('dash.empty')}</p>
            ) : (
              <div className={layoutMode === 'grid'
                ? 'grid grid-cols-[repeat(auto-fit,minmax(min(100%,320px),1fr))] gap-3'
                : `divide-y divide-slate-400/20 rounded-lg ${cardClass}`}>
                {filteredMembers.map(member => {
                  const selected = selectedDeviceId === member.device_id;
                  const list = layoutMode === 'list';
                  return (
                    <article key={member.device_id} className={`min-w-0 grid gap-3 p-3.5 items-center text-xs ${
                      list ? 'lg:grid-cols-[1.2fr_1fr_1fr_auto]' : `rounded-lg ${cardClass}`
                    } ${selected ? 'ring-1 ring-sky-500' : ''}`}>
                      <button type="button" aria-expanded={selected} title={translate('dash.details')}
                        onClick={() => onSelectDevice(selected ? null : member.device_id)}
                        className="text-left min-w-0 cursor-pointer hover:text-sky-500 space-y-1.5">
                        <div className="flex items-center gap-2 justify-between">
                          <span className="truncate text-sm font-semibold" title={memberDisplayName(member)}>{memberDisplayName(member)}</span>
                          <MemberStatus member={member} />
                        </div>
                        <div className={`flex items-center flex-wrap justify-between gap-1 ${textMutedClass}`}>
                          <span className="break-words">{cityLabel(member, translate)}</span>
                          <LocalTime member={member} now={now} />
                        </div>
                        <div className={`truncate text-[11px] ${textMutedClass}`}>
                          {[member.is_anchor && translate('status.anchor'), member.is_local && translate('common.local'), teamLabelOf(member), member.alias].filter(Boolean).join(' · ')}
                        </div>
                      </button>
                      <RttSparkline member={member} history={history} />
                      <div className={`min-w-0 flex flex-col items-start [&>button]:max-w-full ${textMutedClass}`}>
                        <CopyValue value={member.device_id} kind="id" />
                        {member.endpoints.length ? member.endpoints.map(ep => <CopyValue key={ep} value={ep} kind="endpoint" />)
                          : <span className="py-1" title={translate('status.noEndpointHint')}>{translate('status.noEndpoint')}</span>}
                      </div>
                      <div className={`flex items-center justify-between gap-3 ${list ? 'lg:flex-col' : `border-t pt-2 ${dividerClass}`}`}>
                        <button className="cursor-pointer hover:underline" onClick={() => onSelectDevice(selected ? null : member.device_id)}>
                          {translate(selected ? 'common.close' : 'dash.details')}
                        </button>
                        <button className="cursor-pointer inline-flex items-center gap-1 text-sky-500 hover:underline"
                          onClick={() => onSwitchTo3DCockpit(member.zone_id, member.device_id)}>
                          <Globe size={14} />{translate('dash.locate')}
                        </button>
                      </div>
                    </article>
                  );
                })}
              </div>
            )}
          </div>
          {selectedDevice && (
            <aside className={`w-full xl:w-[410px] shrink-0 rounded-lg p-4 space-y-4 [overflow-wrap:anywhere] ${cardClass}`}>
              <div className="flex items-center gap-3 text-xs">
                <h3 className="flex-1 font-semibold text-sm">{memberDisplayName(selectedDevice)}</h3>
                <button className="cursor-pointer text-sky-500" title={translate('dash.locate')}
                  onClick={() => onSwitchTo3DCockpit(selectedDevice.zone_id, selectedDevice.device_id)}><Globe size={16} /></button>
                <button className="cursor-pointer" title={translate('common.close')} onClick={() => onSelectDevice(null)}><X size={16} /></button>
              </div>
              <div className={`text-xs space-y-1 [&>button]:max-w-full ${textMutedClass}`}>
                <div className="flex flex-wrap justify-between gap-1">{cityLabel(selectedDevice, translate)}<LocalTime member={selectedDevice} now={now} /></div>
                <CopyValue key={selectedDevice.device_id} value={selectedDevice.device_id} kind="id" />
                {selectedDevice.endpoints.map(ep => <CopyValue key={ep} value={ep} kind="endpoint" />)}
              </div>
              <RttSparkline member={selectedDevice} history={history} />
                    {/* 4D Orthogonal State Grid */}
                    <div className="space-y-1.5">
                      <div className={`text-xs font-semibold ${textPrimaryClass}`}>
                        {translate('detail.state')}
                      </div>
                      <div className="grid grid-cols-2 gap-2 text-xs">
                        <div className={`p-2.5 rounded-xl ${subtleBgClass}`}>
                          <div className={`text-[11px] ${textMutedClass}`}>1. {translate('detail.membership')}</div>
                          <div
                            className={`font-mono font-semibold mt-0.5 flex items-center gap-1 ${textPrimaryClass}`}
                          >
                            <CheckCircle2 className="w-3.5 h-3.5 text-sky-500" />
                            <span>{translate('detail.registered')} (v{meshData.roster_version})</span>
                          </div>
                        </div>
                        <div className={`p-2.5 rounded-xl ${subtleBgClass}`}>
                          <div className={`text-[11px] ${textMutedClass}`}>2. {translate('status.heartbeat')}</div>
                          <div
                            className={`font-mono font-semibold mt-0.5 ${
                              selectedDevice.online
                                ? isDark
                                  ? 'text-emerald-400'
                                  : 'text-emerald-700'
                                : textMutedClass
                            }`}
                          >
                            <MemberStatus member={selectedDevice} />
                          </div>
                        </div>
                        <div className={`p-2.5 rounded-xl ${subtleBgClass}`}>
                          <div className={`text-[11px] ${textMutedClass}`}>3. {translate('detail.endpoints')}</div>
                          <div
                            className={`font-mono font-semibold mt-0.5 ${
                              selectedDevice.endpoints.length > 0
                                ? textPrimaryClass
                                : isDark
                                ? 'text-amber-400'
                                : 'text-amber-700'
                            }`}
                          >
                            {selectedDevice.endpoints.length > 0
                              ? selectedDevice.endpoints.length
                              : translate('status.noEndpoint')}
                          </div>
                        </div>
                        <div className={`p-2.5 rounded-xl ${subtleBgClass}`}>
                          <div className={`text-[11px] ${textMutedClass}`}>4. {translate('detail.transport')}</div>
                          <div className={`font-mono font-semibold mt-0.5 ${textPrimaryClass}`}>
                            {!selectedDevice.online
                              ? translate('detail.unavailable')
                              : selectedDevice.transport === 'direct'
                              ? translate('detail.direct')
                              : selectedDevice.transport === 'relay'
                              ? translate('detail.relay')
                              : translate('detail.pending')}
                          </div>
                        </div>
                      </div>
                    </div>




                    {/* Collapsible Container Internal Configuration — ★ renders
                        ONLY when the member announced its environment (signed
                        MemberEnv); absence hides the whole block. The fields the
                        member cannot honestly collect (image, CPU quota, inbound
                        port policy beyond the announced endpoints) have no row. */}
                    {selectedDevice.container_config && (
                    <div className={`border rounded-xl overflow-hidden ${dividerClass}`}>
                      <button
                        onClick={() => setShowConfigAccordion(!showConfigAccordion)}
                        className={`w-full px-3 py-2 flex items-center justify-between text-xs font-semibold cursor-pointer ${subtleBgClass} ${textPrimaryClass}`}
                      >
                        <span className="flex items-center gap-1.5">
                          <Sliders className="w-3.5 h-3.5 text-sky-500" />
                          <span
                            className="cursor-help"
                            title={translate('env.hint')}
                          >
                            {translate('env.title')}
                          </span>
                        </span>
                        {showConfigAccordion ? (
                          <ChevronUp className="w-4 h-4" />
                        ) : (
                          <ChevronDown className="w-4 h-4" />
                        )}
                      </button>
                      {showConfigAccordion && (
                        <div
                          className={`p-3 text-[11px] font-mono space-y-1.5 border-t ${dividerClass}`}
                        >
                          {selectedDevice.container_config.version && (
                            <div className="flex justify-between">
                              <span className={textMutedClass}>{translate('env.build')}:</span>
                              <span className={textPrimaryClass}>
                                {selectedDevice.container_config.version}
                              </span>
                            </div>
                          )}
                          <div className="flex justify-between">
                            <span className={textMutedClass}>{translate('env.privileges')}:</span>
                            <span
                              className={`font-semibold ${
                                selectedDevice.container_config.root
                                  ? isDark
                                    ? 'text-amber-400'
                                    : 'text-amber-700'
                                  : isDark
                                  ? 'text-emerald-400'
                                  : 'text-emerald-700'
                              }`}
                            >
                              {selectedDevice.container_config.root ? translate('env.root') : translate('env.user')}
                            </span>
                          </div>
                          {'cap_net_admin' in selectedDevice.container_config && (
                            <div className="flex justify-between">
                              <span className={textMutedClass}>CAP_NET_ADMIN / TUN:</span>
                              <span
                                className={`font-semibold ${
                                  isDark ? 'text-emerald-400' : 'text-emerald-700'
                                }`}
                              >
                                {selectedDevice.container_config.cap_net_admin ? translate('env.yes') : translate('env.no')} /{' '}
                                {selectedDevice.container_config.tun_device ? translate('env.enabled') : translate('env.disabled')}
                              </span>
                            </div>
                          )}
                          {selectedDevice.container_config.memory_limit && (
                            <div className="flex justify-between">
                              <span className={textMutedClass}>{translate('env.limit')}:</span>
                              <span className={textPrimaryClass}>
                                {selectedDevice.container_config.memory_limit}
                              </span>
                            </div>
                          )}
                          {selectedDevice.container_config.workdir && (
                            <div className="flex justify-between">
                              <span className={textMutedClass}>{translate('env.path')}:</span>
                              <span className={textPrimaryClass}>
                                {selectedDevice.container_config.workdir}
                              </span>
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                    )}

                    {/* Collapsible Diagnostic Reason & Actionable Suggestion */}
                    <div className={`border rounded-xl overflow-hidden ${dividerClass}`}>
                      <button
                        onClick={() => setShowDiagnosticsAccordion(!showDiagnosticsAccordion)}
                        className={`w-full px-3 py-2 flex items-center justify-between text-xs font-semibold cursor-pointer ${subtleBgClass} ${textPrimaryClass}`}
                      >
                        <span className="flex items-center gap-1.5">
                          <AlertTriangle className="w-3.5 h-3.5 text-amber-500" />
                          <span>{translate('diag.title')}</span>
                        </span>
                        {showDiagnosticsAccordion ? (
                          <ChevronUp className="w-4 h-4" />
                        ) : (
                          <ChevronDown className="w-4 h-4" />
                        )}
                      </button>
                      {showDiagnosticsAccordion && (
                        <div
                          className={`p-3 text-xs space-y-1.5 border-t leading-relaxed ${dividerClass}`}
                        >
                          <div className={textPrimaryClass}>
                            <strong>{translate('diag.reason')}: </strong>
                            {selectedDevice.diagnostic_reason}
                          </div>
                          <div className={textMutedClass}>
                            <strong>{translate('diag.action')}: </strong>
                            {selectedDevice.diagnostic_suggestion}
                          </div>
                        </div>
                      )}
                    </div>
                </aside>
          )}
        </div>
      </div>
    </div>
  );
};

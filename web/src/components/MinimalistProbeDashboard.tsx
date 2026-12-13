import React, { useState, useEffect } from 'react';
import { MeshApiResponse, MeshMember } from '../data/meshSnapshots';
import { memberDisplayName } from '../data/liveMesh';
import {
  Search,
  Globe,
  ChevronDown,
  ChevronUp,
  CheckCircle2,
  AlertTriangle,
  Sliders,
  ShieldCheck,
  Box,
  Layers,
  LayoutGrid,
  List,
  ArrowUp,
  ArrowDown,
  Radio,
  Cpu,
  Gauge,
} from 'lucide-react';

export type ColorSchemePreference = 'light' | 'dark' | 'system';

interface MinimalistProbeDashboardProps {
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

/**
 * Runtime telemetry for one device.
 *
 * cmesh does NOT collect any of this. The roster (`GET /api/mesh`) carries
 * identity, membership, liveness, endpoints and transport — no CPU, memory,
 * disk, traffic, SLA or packet loss. The prototype invented a table of those
 * numbers for five fake devices, fell back to it for every real member, and
 * jittered the values on a 1.5 s timer so they looked live. Every device card
 * therefore showed an uptime, an SLA and a traffic total that never happened
 * (doubao-cloud-vm-01, round 59). Moving fabricated numbers are worse than
 * none: they are indistinguishable from measurement.
 *
 * The type stays because the cards read it. Everything is optional, and
 * undefined means "not collected" — which is what the UI now says.
 */
interface NodeRuntimeTelemetry {
  // flag, osDistro and kernelArch stay OPTIONAL and are never populated: they
  // were part of the invented table too (🇭🇰 HKG / Alpine 3.20 / Linux 6.6 ·
  // x86_64). Leaving them undefined makes the cards render nothing where a
  // guessed flag or distro used to appear.
  flag?: string;
  osDistro?: string;
  kernelArch?: string;
  uptimeStr?: string;
  cpuCores?: number;
  cpuPercent?: number;
  memUsedGb?: number;
  memTotalGb?: number;
  diskUsedGb?: number;
  diskTotalGb?: number;
  netUpMbps?: number;
  netDownMbps?: number;
  trafficUpGb?: number;
  trafficDownGb?: number;
  load1?: number;
  sparkline?: number[];
  pingSeriesDirect?: number[];
  pingSeriesAnchor?: number[];
  pingSeriesRelay?: number[];
  slaPercent?: number;
  packetLossPercent?: number;
}

/** What the cards print where a value cmesh does not collect would go. */
const NOT_COLLECTED = '未采集';

export const MinimalistProbeDashboard: React.FC<MinimalistProbeDashboardProps> = ({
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
  const [showServiceMonitor, setShowServiceMonitor] = useState<boolean>(true);
  const [showTopologyStrip, setShowTopologyStrip] = useState<boolean>(false);
  const [showConfigAccordion, setShowConfigAccordion] = useState<boolean>(false);
  const [showDiagnosticsAccordion, setShowDiagnosticsAccordion] = useState<boolean>(false);
  const [drilldownTab, setDrilldownTab] = useState<'ping_chart' | 'load_chart'>('ping_chart');

  // Runtime telemetry is not collected by cmesh. The panel is read-only;
  // operations belong to the CLI and do not get simulated here.

  // There used to be a 1.5 s setInterval here that jittered the invented
  // telemetry so it looked live. cmesh does not collect runtime metrics, and
  // animating a fabrication is the worst version of it, so the loop is gone
  // rather than emptied (doubao-cloud-vm-01, round 59).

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

  // Progress bar color feedback (<70% cyan/emerald, 70%-88% amber warning, >=88% rose alert)
  const getProgressBarColor = (pct: number, online: boolean) => {
    if (!online) return isDark ? 'bg-slate-700' : 'bg-slate-300';
    if (pct >= 88) return 'bg-rose-500';
    if (pct >= 70) return 'bg-amber-500';
    return 'bg-emerald-500';
  };

  const getDeviceStatusPresentation = (m: MeshMember) => {
    const hasEndpoints = m.endpoints.length > 0;
    if (!m.online) {
      return {
        glyph: '○',
        label: '离线 (在册)',
        dotClass: 'bg-slate-400',
        tone: isDark ? 'text-slate-400' : 'text-slate-500',
        transportText: '不可达 · 保留在名册',
      };
    }
    if (m.is_anchor) {
      return {
        glyph: '◈',
        label: '公网锚点',
        dotClass: 'bg-sky-400 shadow-[0_0_8px_rgba(56,189,248,0.85)]',
        tone: isDark ? 'text-sky-400' : 'text-sky-700',
        transportText: '自托管锚点 (Direct)',
      };
    }
    if (!hasEndpoints) {
      return {
        glyph: '◆',
        label: '无入站端点',
        dotClass: 'bg-amber-400 shadow-[0_0_8px_rgba(251,191,36,0.75)]',
        tone: isDark ? 'text-amber-400' : 'text-amber-700',
        transportText: '仅出站连接 (Outbound)',
      };
    }
    if (m.transport === 'relay') {
      return {
        glyph: '⇄',
        label: '锚点中继',
        dotClass: 'bg-amber-400 shadow-[0_0_8px_rgba(251,191,36,0.75)]',
        tone: isDark ? 'text-amber-400' : 'text-amber-700',
        transportText: '受控加密中继 (Relay)',
      };
    }
    return {
      glyph: '●',
      label: 'P2P 直连',
      dotClass: 'bg-emerald-400 shadow-[0_0_8px_rgba(52,211,153,0.85)]',
      tone: isDark ? 'text-emerald-400' : 'text-emerald-700',
      transportText: '点对点直连 (Direct P2P)',
    };
  };

  // The device's team chip text: team name when assigned, 未归属
  // otherwise — the honest answer for an old device or a claim without a
  // valid signed assignment.
  const teamLabelOf = (m: MeshMember): string =>
    m.team_name || m.team_id || '未归属';

  // Render lightweight SVG Sparkline
  const renderSparkline = (
    values: number[],
    online: boolean,
    accent: 'emerald' | 'sky' | 'amber'
  ) => {
    if (!online) {
      return (
        <svg viewBox="0 0 120 28" className="w-24 h-6 overflow-visible opacity-40">
          <line
            x1="0"
            y1="22"
            x2="120"
            y2="22"
            stroke="currentColor"
            strokeWidth="1.5"
            strokeDasharray="3 3"
          />
        </svg>
      );
    }
    const max = Math.max(...values, 100);
    const min = 0;
    const pts = values
      .map((v, idx) => {
        const x = (idx / Math.max(1, values.length - 1)) * 120;
        const y = 25 - ((v - min) / (max - min)) * 21;
        return `${x.toFixed(1)},${y.toFixed(1)}`;
      })
      .join(' ');

    const strokeColor =
      accent === 'sky' ? '#0284c7' : accent === 'amber' ? '#d97706' : '#10b981';

    return (
      <svg viewBox="0 0 120 28" className="w-24 h-6 overflow-visible">
        <polyline
          fill="none"
          stroke={strokeColor}
          strokeWidth="1.85"
          strokeLinecap="round"
          strokeLinejoin="round"
          points={pts}
        />
      </svg>
    );
  };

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
                组网探针台
              </span>
            </div>

            <span className={textMutedClass}>·</span>

            {/* The "实时流推送 (1.5s)" toggle is gone with the fabricated
                telemetry it animated: there is no stream to enable. */}
            <span
              className={`px-2.5 py-1 rounded-lg text-[11px] font-mono border ${subtleBgClass} ${textMutedClass}`}
              title="cmesh 只上报身份/成员/存活/端点/传输；CPU、内存、磁盘、流量、SLA 一律未采集"
            >
              ○ 运行时指标：未采集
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
                <span>卡片矩阵</span>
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
                <span>流式列表</span>
              </button>
            </div>
          </div>
        </div>

        {/* ================= 1. BENTO HERO STATS (顶部全局概览区 — 4 大毛玻璃指标卡) ================= */}
        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3.5">
          {/* Hero Stat 1: Total & Online Nodes */}
          <div className={`p-4 rounded-xl flex flex-col justify-between ${cardClass}`}>
            <div className="flex items-center justify-between text-xs">
              <span className={textMutedClass}>在线节点 / 名册总数</span>
              <span
                className={`font-mono text-[11px] font-semibold tabular-nums ${
                  isDark ? 'text-emerald-400' : 'text-emerald-700'
                }`}
              >
                ● {onlineRate == null ? '未同步' : `${onlineRate}% 在线率`}
              </span>
            </div>
            <div className="mt-2.5 flex items-baseline justify-between">
              <div className="flex items-baseline gap-1.5 font-mono tabular-nums">
                <span className={`text-3xl font-bold ${textPrimaryClass}`}>
                  {onlineMembers.length}
                </span>
                <span className={`text-base ${textMutedClass}`}>
                  / {meshData.members.length} 台
                </span>
              </div>
              <div className="text-xs font-mono tabular-nums flex items-center gap-2">
                <span className={isDark ? 'text-emerald-400' : 'text-emerald-700 font-semibold'}>
                  {onlineMembers.length} 在线
                </span>
                <span className={textMutedClass}>·</span>
                <span className={textMutedClass}>{offlineMembers.length} 离线</span>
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
            title="用户态加密流量 · 零 root / 零 TUN · 直连与中继聚合"
          >
            <div className="flex items-center justify-between text-xs">
              <span className={textMutedClass}>全网实时上下行速率</span>
            </div>
            <div className="mt-2 grid grid-cols-2 gap-2 font-mono tabular-nums">
              <div>
                <div
                  className={`text-[11px] flex items-center gap-0.5 ${
                    isDark ? 'text-sky-400' : 'text-sky-700 font-medium'
                  }`}
                >
                  <ArrowUp className="w-3 h-3" />
                  <span>出站</span>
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
                  <span>入站</span>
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
              <span className={textMutedClass}>累计总流量 & 通道结构</span>
              <span
                className={`font-mono text-[11px] font-semibold tabular-nums ${
                  isDark ? 'text-sky-400' : 'text-sky-700'
                }`}
              >
                {directMembers.length} 直连 / {noEndpointMembers.length} 无端点
              </span>
            </div>
            <div className="mt-2 flex items-baseline gap-2 font-mono tabular-nums">
              <span className={`text-2xl font-bold ${textPrimaryClass}`}>
                {totalTrafficUpGb == null || totalTrafficDownGb == null
                  ? NOT_COLLECTED
                  : `${((totalTrafficUpGb + totalTrafficDownGb) / 1024).toFixed(2)} TB`}
              </span>
              <span className={`text-xs ${textMutedClass}`}>周期累计吞吐</span>
            </div>
            <div
              className={`mt-2 text-[11px] font-mono tabular-nums flex items-center justify-between ${textMutedClass}`}
            >
              <span>↑ 出站 {totalTrafficUpGb == null ? NOT_COLLECTED : `${(totalTrafficUpGb / 1024).toFixed(2)} TB`}</span>
              <span>↓ 入站 {totalTrafficDownGb == null ? NOT_COLLECTED : `${(totalTrafficDownGb / 1024).toFixed(2)} TB`}</span>
            </div>
          </div>

          {/* Hero Stat 4: Self-Hosted Anchor & 3D Cockpit Jump */}
          <div className={`p-4 rounded-xl flex flex-col justify-between ${cardClass}`}>
            <div className="flex items-center justify-between text-xs">
              <span className={textMutedClass}>自托管信任锚点</span>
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
                {meshData.is_cached ? '▲ 缓存快照' : '● 实时同步'}
              </span>
            </div>
            <div className={`mt-2 font-mono text-sm font-bold truncate ${textPrimaryClass}`}>
              {/* The fallbacks here used to be 'anchor-hk-01' and
                  '203.0.113.10:41820' — a device name and a public address that
                  belong to nobody. When the roster has no anchor, say so. */}
              ◈ {anchorNode ? memberDisplayName(anchorNode) : '未发现锚点'}
              {anchorNode?.geo_city ? ` (${anchorNode.geo_city.split(' ')[0]})` : ''}
            </div>
            <div className="mt-2.5 flex items-center justify-between gap-2">
              <span className={`text-[11px] font-mono tabular-nums truncate ${textMutedClass}`}>
                {anchorNode ? anchorNode.endpoints[0] || '无入站端点 (仅出站)' : '—'}
              </span>
              <button
                onClick={() => onSwitchTo3DCockpit(selectedZoneId, selectedDeviceId)}
                className="px-2.5 py-1 bg-sky-600 hover:bg-sky-500 text-white rounded-lg text-xs font-medium flex items-center gap-1 transition-colors cursor-pointer shrink-0 shadow-xs"
              >
                <Globe className="w-3.5 h-3.5" />
                <span>3D 拓扑</span>
              </button>
            </div>
          </div>
        </div>

        {/* ================= TEAM (用户组) FILTER & SUMMARY CARDS ================= */}
        {(meshData.teams?.length ?? 0) > 0 && (
          <div className={`p-3 rounded-xl space-y-3 ${cardClass}`}>
            <div className="flex flex-wrap items-center gap-1.5 text-xs">
              <span className={`font-mono text-[11px] tracking-wider mr-1 ${textMutedClass}`}>用户组</span>
              {[
                { key: 'all', label: '全部组', unassigned: false },
                { key: '__unassigned__', label: '未归属', unassigned: true },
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
                      {t.team_name || t.team_id || '未归属'}
                    </div>
                    <div className={`mt-1 flex items-baseline gap-2 text-xs ${textMutedClass}`}>
                      <span className="font-mono tabular-nums">在册 {t.registered}</span>
                      <span className="font-mono tabular-nums text-emerald-500">在线 {t.online}</span>
                      <span className="font-mono tabular-nums text-slate-500">离线 {t.offline}</span>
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
              全部区域 ({meshData.members.length})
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
                placeholder="搜索节点 / 地区 / IP..."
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
                  { key: 'all', label: '全部' },
                  { key: 'online', label: '在线' },
                  { key: 'offline', label: '离线' },
                  { key: 'no_endpoint', label: '无端点' },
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
              {showTopologyStrip ? '收起拓扑简图' : '2D 拓扑简图'}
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
                  title="点击任意节点可展开右侧下钻详情"
                >
                  2D 组网连通关系简图
                </span>
              </div>
              <div
                className={`flex flex-wrap items-center gap-4 text-[11px] font-mono ${textMutedClass}`}
              >
                <span>─── 实线: 直连</span>
                <span>- - - 虚线: 中继 / 仅出站</span>
              </div>
            </div>
            <div className="mt-3 grid grid-cols-1 md:grid-cols-5 gap-2.5">
              {meshData.members.map((m) => {
                const st = getDeviceStatusPresentation(m);
                const t: NodeRuntimeTelemetry = telemetryMap[m.device_id] || {};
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
                        {t.flag} {memberDisplayName(m)}
                      </span>
                      <span className={st.tone}>{st.glyph}</span>
                    </div>
                    <div className={`text-[11px] font-mono mt-1 truncate ${textMutedClass}`}>
                      {m.endpoints[0] || 'endpoints: [] (仅出站)'}
                    </div>
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {/* ================= 2. CORE NODE MATRIX (GRID) / STREAM LIST + DRILL-DOWN DRAWER ================= */}
        <div className="flex flex-col xl:flex-row items-start gap-5">
          {/* Left / Main Area: Grid Matrix or Stream List */}
          <div className="flex-1 w-full space-y-4">
            {layoutMode === 'grid' ? (
              /* ---------- EDGE-LIT GLASSMORPHISM BENTO CARDS (GRID MATRIX) ---------- */
              <div className="grid grid-cols-1 md:grid-cols-2 2xl:grid-cols-3 gap-4">
                {filteredMembers.map((member) => {
                  const st = getDeviceStatusPresentation(member);
                  const t: NodeRuntimeTelemetry = telemetryMap[member.device_id] || {};
                  const isSelected = selectedDeviceId === member.device_id;
                  // ★ THE COLLAPSE. cmesh collects no runtime telemetry today
                  // (the map above stays empty by design), so the full
                  // CPU/RAM/DISK/速度/累计流量 block rendered five 未采集
                  // labels per card and drowned the facts the card DOES
                  // have: state, endpoints, RTT. A member with no telemetry
                  // entry gets ONE honest line instead; the bars come back
                  // the moment a telemetry entry exists for it.
                  const hasTelemetry = telemetryMap[member.device_id] != null;
                  // Percentages are only meaningful when both halves exist.
                  const memPct =
                    member.online && t.memUsedGb != null && t.memTotalGb
                      ? Math.round((t.memUsedGb / t.memTotalGb) * 100)
                      : null;
                  const diskPct =
                    t.diskUsedGb != null && t.diskTotalGb
                      ? Math.round((t.diskUsedGb / t.diskTotalGb) * 100)
                      : null;
                  const cpuPct = member.online ? t.cpuPercent : 0;
                  const rttSeries = t.pingSeriesDirect ?? [];
                  const latestRtt = rttSeries.length ? rttSeries[rttSeries.length - 1] : null;

                  return (
                    <div
                      key={member.device_id}
                      onClick={() => {
                        onSelectZone(member.zone_id);
                        onSelectDevice(isSelected ? null : member.device_id);
                      }}
                      className={`rounded-xl p-4 transition-all duration-200 cursor-pointer flex flex-col justify-between ${cardClass} ${
                        isSelected
                          ? 'ring-2 ring-sky-500'
                          : !member.online
                          ? 'opacity-75 hover:opacity-100'
                          : 'hover:-translate-y-0.5'
                      }`}
                    >
                      {/* 1. Card Header: Flag + Node Name + Distro | Breathing Status Dot + Uptime */}
                      <div>
                        <div className="flex items-start justify-between gap-2">
                          <div className="min-w-0">
                            <div className="flex items-center gap-2">
                              <span className="text-base leading-none" aria-hidden="true">
                                {t.flag}
                              </span>
                              <span
                                className={`font-mono text-sm font-bold truncate ${textPrimaryClass}`}
                              >
                                {memberDisplayName(member)}
                              </span>
                              {member.is_anchor && (
                                <span
                                  className={`text-[10px] font-mono font-semibold ${
                                    isDark ? 'text-sky-400' : 'text-sky-700'
                                  }`}
                                >
                                  [ANCHOR]
                                </span>
                              )}
                              {member.is_local && (
                                <span
                                  className={`text-[10px] font-mono font-semibold ${
                                    isDark ? 'text-emerald-400' : 'text-emerald-700'
                                  }`}
                                >
                                  [本地]
                                </span>
                              )}
                            </div>
                            <div
                              className={`text-[11px] font-mono mt-1 flex items-center gap-1.5 truncate ${textMutedClass}`}
                            >
                              <span>{t.osDistro}</span>
                              <span>·</span>
                              <span>{member.geo_city.split(' ')[0]}</span>
                              <span>·</span>
                              <span>组 {teamLabelOf(member)}</span>
                              <span>·</span>
                              <span>{member.alias}</span>
                            </div>
                          </div>

                          {/* Right: Breathing Status Indicator + Uptime */}
                          <div className="text-right shrink-0">
                            <div className="inline-flex items-center gap-1.5 font-mono text-xs font-semibold">
                              <span className={`w-2 h-2 rounded-full ${st.dotClass}`} />
                              <span className={st.tone}>
                                {st.glyph} {st.label}
                              </span>
                            </div>
                            <div
                              className={`text-[11px] font-mono tabular-nums mt-0.5 ${textMutedClass}`}
                            >
                              {member.online
                                ? `在线 ${t.uptimeStr ?? '未采集'}`
                                : (t.uptimeStr ?? '—')}
                            </div>
                          </div>
                        </div>

                        {/* 2. Core Resource Progress Bars (CPU / RAM / Disk) —
                            collapsed to one line while the member reports no
                            telemetry (see THE COLLAPSE above). */}
                        {hasTelemetry ? (
                        <div className="mt-4 space-y-2.5">
                          {/* CPU Bar */}
                          <div>
                            <div className="flex items-center justify-between text-[11px] font-mono tabular-nums mb-1">
                              <span className={`flex items-center gap-1 ${textMutedClass}`}>
                                <Cpu className="w-3 h-3" />
                                <span>
                                  CPU{t.cpuCores != null ? ` (${t.cpuCores}C)` : ''}
                                </span>
                              </span>
                              <span
                                className={
                                  cpuPct == null
                                    ? textMutedClass
                                    : cpuPct >= 85
                                    ? 'text-rose-500 font-bold'
                                    : cpuPct >= 70
                                    ? 'text-amber-500 font-semibold'
                                    : textPrimaryClass
                                }
                              >
                                {!member.online
                                  ? '—'
                                  : cpuPct == null
                                  ? NOT_COLLECTED
                                  : `${cpuPct}%`}
                              </span>
                            </div>
                            <div className="h-1.5 w-full rounded-full bg-slate-500/20 overflow-hidden">
                              <div
                                className={`h-full rounded-full transition-all duration-500 ${getProgressBarColor(
                                  cpuPct ?? 0,
                                  member.online
                                )}`}
                                style={{ width: `${cpuPct ?? 0}%` }}
                              />
                            </div>
                          </div>

                          {/* RAM & Disk Side-by-Side */}
                          <div className="grid grid-cols-2 gap-3">
                            <div>
                              <div className="flex items-center justify-between text-[11px] font-mono tabular-nums mb-1">
                                <span className={textMutedClass}>RAM</span>
                                <span className={textPrimaryClass}>
                                  {member.online && t.memUsedGb != null && t.memTotalGb
                                    ? `${t.memUsedGb.toFixed(1)}/${t.memTotalGb}G`
                                    : member.online
                                    ? NOT_COLLECTED
                                    : '—'}
                                </span>
                              </div>
                              <div className="h-1.5 w-full rounded-full bg-slate-500/20 overflow-hidden">
                                <div
                                  className={`h-full rounded-full transition-all duration-500 ${getProgressBarColor(
                                    memPct ?? 0,
                                    member.online
                                  )}`}
                                  style={{ width: `${memPct ?? 0}%` }}
                                />
                              </div>
                            </div>

                            <div>
                              <div className="flex items-center justify-between text-[11px] font-mono tabular-nums mb-1">
                                <span className={textMutedClass}>DISK</span>
                                <span className={textPrimaryClass}>
                                  {diskPct == null ? NOT_COLLECTED : `${diskPct}%`}
                                </span>
                              </div>
                              <div className="h-1.5 w-full rounded-full bg-slate-500/20 overflow-hidden">
                                <div
                                  className={`h-full rounded-full transition-all duration-500 ${getProgressBarColor(
                                    diskPct ?? 0,
                                    true
                                  )}`}
                                  style={{ width: `${diskPct ?? 0}%` }}
                                />
                              </div>
                            </div>
                          </div>
                        </div>
                        ) : (
                          <div className={`mt-3.5 pt-3 border-t ${dividerClass}`}>
                            <span
                              className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md border text-[10px] font-mono ${subtleBgClass} ${textMutedClass} cursor-help`}
                              title="运行时指标未采集 · cmesh 不采集节点遥测（身份 / 存活 / 端点 / 传输照常上报）"
                            >
                              <Cpu className="w-3 h-3 shrink-0" />
                              <span>{NOT_COLLECTED}</span>
                            </span>
                          </div>
                        )}

                        {/* 3. Network Speed + Sparkline. Offline, uncollected and
                            zero all read differently on purpose: rendering an
                            absent measurement as "0.0 MB/s" would claim we
                            measured an idle link. This section rides the same
                            collapse: without a telemetry entry there is no
                            speed, no sparkline and no 累计流量 row to show. */}
                        {hasTelemetry && (
                        <div
                          className={`mt-3.5 pt-3 border-t flex items-center justify-between gap-2 ${dividerClass}`}
                        >
                          <div className="space-y-0.5 font-mono tabular-nums text-xs">
                            <div className="flex items-center gap-3">
                              <span
                                className={`font-semibold ${
                                  isDark ? 'text-sky-400' : 'text-sky-700'
                                }`}
                              >
                                ↑{' '}
                                {!member.online
                                  ? '—'
                                  : t.netUpMbps != null
                                  ? `${t.netUpMbps.toFixed(1)} MB/s`
                                  : NOT_COLLECTED}
                              </span>
                              <span
                                className={`font-semibold ${
                                  isDark ? 'text-emerald-400' : 'text-emerald-700'
                                }`}
                              >
                                ↓{' '}
                                {!member.online
                                  ? '—'
                                  : t.netDownMbps != null
                                  ? `${t.netDownMbps.toFixed(1)} MB/s`
                                  : NOT_COLLECTED}
                              </span>
                            </div>
                            <div className={`text-[11px] ${textMutedClass}`}>
                              {t.trafficUpGb != null && t.trafficDownGb != null
                                ? `累计 ↑${t.trafficUpGb.toFixed(0)}G / ↓${t.trafficDownGb.toFixed(
                                    0
                                  )}G`
                                : `累计流量 ${NOT_COLLECTED}`}
                            </div>
                          </div>

                          {/* Embedded SVG Sparkline */}
                          <div className="flex flex-col items-end">
                            {renderSparkline(
                              t.sparkline ?? [],
                              member.online,
                              member.is_anchor
                                ? 'sky'
                                : member.endpoints.length === 0
                                ? 'amber'
                                : 'emerald'
                            )}
                            <span className={`text-[10px] font-mono tabular-nums ${textMutedClass}`}>
                              {!member.online
                                ? '离线'
                                : latestRtt != null
                                ? `RTT ~${latestRtt}ms`
                                : `RTT ${NOT_COLLECTED}`}
                            </span>
                          </div>
                        </div>
                        )}
                      </div>

                      {/* 4. cmesh Networking Footer: Endpoint + Quick Probe Actions */}
                      <div
                        className={`mt-3 pt-2.5 border-t flex items-center justify-between gap-2 text-[11px] font-mono ${dividerClass}`}
                        onClick={(e) => e.stopPropagation()}
                      >
                        <span className={`truncate tabular-nums ${textMutedClass}`}>
                          {member.endpoints.length > 0
                            ? member.endpoints[0]
                            : '◆ 未公告入站端点 (仅出站)'}
                        </span>
                        <div className="flex items-center gap-1.5 shrink-0">
                          <button
                            onClick={() => onSwitchTo3DCockpit(member.zone_id, member.device_id)}
                            className={`px-2 py-0.5 rounded-md border transition-colors cursor-pointer ${
                              isDark
                                ? 'border-white/15 hover:border-sky-400 text-slate-200 hover:text-sky-300'
                                : 'border-slate-300/80 bg-white/60 hover:border-sky-600 text-slate-700 hover:text-sky-700'
                            }`}
                          >
                            3D定位
                          </button>
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            ) : (
              /* ---------- COMPACT STREAM LIST VIEW (LIST VIEW) ---------- */
              <div className={`rounded-xl overflow-hidden ${cardClass}`}>
                <div className="overflow-x-auto">
                  <table className="w-full text-left border-collapse">
                    <thead>
                      <tr
                        className={`border-b text-[11px] font-mono font-semibold ${dividerClass} ${textMutedClass}`}
                      >
                        <th className="py-2.5 px-3.5">状态</th>
                        <th className="py-2.5 px-3.5">节点名称 / 地区</th>
                        <th className="py-2.5 px-3.5">运行时 / 系统</th>
                        <th className="py-2.5 px-3.5">在线时长</th>
                        <th className="py-2.5 px-3.5">CPU</th>
                        <th className="py-2.5 px-3.5">内存 (RAM)</th>
                        <th className="py-2.5 px-3.5">实时网络 (↑/↓)</th>
                        <th className="py-2.5 px-3.5">组网端点</th>
                        <th className="py-2.5 px-3.5 text-right">操作</th>
                      </tr>
                    </thead>
                    <tbody className={`divide-y text-xs font-mono ${dividerClass}`}>
                      {filteredMembers.map((member) => {
                        const st = getDeviceStatusPresentation(member);
                        const t: NodeRuntimeTelemetry = telemetryMap[member.device_id] || {};
                        const isSelected = selectedDeviceId === member.device_id;
                        const cpuPct = member.online ? t.cpuPercent : 0;
                        const memPct =
                          member.online && t.memUsedGb != null && t.memTotalGb
                            ? Math.round((t.memUsedGb / t.memTotalGb) * 100)
                            : null;

                        return (
                          <tr
                            key={member.device_id}
                            onClick={() => {
                              onSelectZone(member.zone_id);
                              onSelectDevice(isSelected ? null : member.device_id);
                            }}
                            className={`transition-colors cursor-pointer ${
                              isSelected
                                ? 'bg-sky-500/15'
                                : isDark
                                ? 'hover:bg-white/[0.04]'
                                : 'hover:bg-white/60'
                            }`}
                          >
                            <td className="py-2.5 px-3.5 whitespace-nowrap">
                              <span
                                className={`inline-flex items-center gap-1.5 font-semibold ${st.tone}`}
                              >
                                <span className={`w-2 h-2 rounded-full ${st.dotClass}`} />
                                <span>
                                  {st.glyph} {st.label}
                                </span>
                              </span>
                            </td>
                            <td className="py-2.5 px-3.5 whitespace-nowrap">
                              <div className={`font-bold ${textPrimaryClass}`}>
                                {t.flag} {memberDisplayName(member)}
                              </div>
                              <div className={`text-[10px] ${textMutedClass}`}>
                                {member.geo_city} · 组 {teamLabelOf(member)}
                              </div>
                            </td>
                            <td className={`py-2.5 px-3.5 whitespace-nowrap ${textMutedClass}`}>
                              {t.osDistro}
                            </td>
                            <td
                              className={`py-2.5 px-3.5 whitespace-nowrap tabular-nums ${textMutedClass}`}
                            >
                              {t.uptimeStr}
                            </td>
                            <td className="py-2.5 px-3.5 whitespace-nowrap w-28">
                              <div className="flex items-center justify-between text-[11px] tabular-nums mb-1">
                                <span>
                                  {!member.online
                                    ? '—'
                                    : cpuPct == null
                                    ? NOT_COLLECTED
                                    : `${cpuPct}%`}
                                </span>
                              </div>
                              <div className="h-1.5 w-20 rounded-full bg-slate-500/20 overflow-hidden">
                                <div
                                  className={`h-full rounded-full transition-all duration-500 ${getProgressBarColor(
                                    cpuPct ?? 0,
                                    member.online
                                  )}`}
                                  style={{ width: `${cpuPct ?? 0}%` }}
                                />
                              </div>
                            </td>
                            <td className="py-2.5 px-3.5 whitespace-nowrap w-28">
                              <div className="flex items-center justify-between text-[11px] tabular-nums mb-1">
                                <span>
                                  {!member.online
                                    ? '—'
                                    : memPct == null
                                    ? NOT_COLLECTED
                                    : `${memPct}%`}
                                </span>
                              </div>
                              <div className="h-1.5 w-20 rounded-full bg-slate-500/20 overflow-hidden">
                                <div
                                  className={`h-full rounded-full transition-all duration-500 ${getProgressBarColor(
                                    memPct ?? 0,
                                    member.online
                                  )}`}
                                  style={{ width: `${memPct ?? 0}%` }}
                                />
                              </div>
                            </td>
                            <td className="py-2.5 px-3.5 whitespace-nowrap tabular-nums">
                              <span className={isDark ? 'text-sky-400' : 'text-sky-700 font-semibold'}>
                                ↑{!member.online ? '—' : t.netUpMbps != null ? t.netUpMbps.toFixed(1) : NOT_COLLECTED}M
                              </span>{' '}
                              <span
                                className={
                                  isDark ? 'text-emerald-400' : 'text-emerald-700 font-semibold'
                                }
                              >
                                ↓{!member.online ? '—' : t.netDownMbps != null ? t.netDownMbps.toFixed(1) : NOT_COLLECTED}M
                              </span>
                            </td>
                            <td
                              className={`py-2.5 px-3.5 whitespace-nowrap tabular-nums ${textMutedClass}`}
                            >
                              {member.endpoints[0] || '无入站端点'}
                            </td>
                            <td
                              className="py-2.5 px-3.5 whitespace-nowrap text-right"
                              onClick={(e) => e.stopPropagation()}
                            >
                              <button
                                onClick={() =>
                                  onSwitchTo3DCockpit(member.zone_id, member.device_id)
                                }
                                className={`px-2 py-0.5 rounded-md border text-[11px] cursor-pointer ${
                                  isDark
                                    ? 'border-sky-400/40 text-sky-300 hover:bg-sky-500/15'
                                    : 'border-sky-600/40 text-sky-700 hover:bg-sky-50'
                                }`}
                              >
                                3D 定位
                              </button>
                            </td>
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              </div>
            )}

            {/* ================= 3. BOTTOM SERVICE AVAILABILITY & MULTI-PATH PING MONITOR (底部服务拨测区) */}
            <div className={`rounded-xl overflow-hidden ${cardClass}`}>
              <button
                onClick={() => setShowServiceMonitor(!showServiceMonitor)}
                className={`w-full px-4 py-3 flex items-center justify-between text-xs font-semibold cursor-pointer ${
                  isDark ? 'hover:bg-white/[0.02]' : 'hover:bg-white/40'
                }`}
              >
                <div className="flex items-center gap-2">
                  <Gauge className={`w-4 h-4 ${isDark ? 'text-emerald-400' : 'text-emerald-600'}`} />
                  <span className={textPrimaryClass}>可用性拨测 · 锚点心跳 / RTT / 丢包率</span>
                </div>
                <div className={`flex items-center gap-2 font-mono text-[11px] ${textMutedClass}`}>
                  {showServiceMonitor ? (
                    <ChevronUp className="w-4 h-4" />
                  ) : (
                    <ChevronDown className="w-4 h-4" />
                  )}
                </div>
              </button>

              {showServiceMonitor && (
                <div className={`p-4 border-t space-y-2.5 ${dividerClass}`}>
                  {meshData.members.map((m) => {
                    const t: NodeRuntimeTelemetry = telemetryMap[m.device_id] || {};
                    const pingSeries = t.pingSeriesDirect ?? [];
                    // No samples means no average. Showing 0 ms would read as
                    // a perfect link; the honest answer is "not measured".
                    const avgRtt = pingSeries.length
                      ? Math.round(pingSeries.reduce((a, b) => a + b, 0) / pingSeries.length)
                      : null;
                    return (
                      <div
                        key={m.device_id}
                        className={`p-3 rounded-xl flex flex-col md:flex-row md:items-center justify-between gap-3 ${subtleBgClass}`}
                      >
                        <div className="flex items-center gap-2.5 min-w-[210px]">
                          <span>{t.flag}</span>
                          <div>
                            <div className={`text-xs font-mono font-bold ${textPrimaryClass}`}>
                              {memberDisplayName(m)}
                            </div>
                            <div className={`text-[11px] font-mono ${textMutedClass}`}>
                              {/* The old labels named a fixed geography
                                  ("香港锚点信标 (UDP 41820)") regardless of what
                                  the device actually is — cmesh does not know
                                  where it is, and the port was the prototype's. */}
                              {m.is_anchor
                                ? '锚点（本部署）'
                                : m.endpoints.length > 0
                                ? '已公告入站端点 · 可直连'
                                : '无入站端点 · 仅出站'}
                            </div>
                          </div>
                        </div>

                        {/* 12-Slot Availability & Latency Micro-Bars. With no
                            samples the row is empty rather than 12 fabricated
                            bars. */}
                        <div className="flex items-center gap-1 flex-1 max-w-md">
                          {(t.pingSeriesDirect ?? []).map((rtt, idx) => {
                            const barColor = !m.online
                              ? 'bg-slate-500/35'
                              : rtt > 65
                              ? 'bg-amber-400'
                              : 'bg-emerald-500';
                            return (
                              <div
                                key={idx}
                                title={`${memberDisplayName(m)}: ${m.online ? `${rtt} ms` : '离线'}`}
                                className={`h-4 flex-1 rounded-xs transition-all duration-300 ${barColor}`}
                              />
                            );
                          })}
                        </div>

                        <div className="flex items-center gap-4 font-mono text-xs tabular-nums shrink-0">
                          {t.slaPercent == null &&
                          t.packetLossPercent == null &&
                          avgRtt == null ? (
                            <span
                              className={`text-[10px] font-mono ${textMutedClass} cursor-help`}
                              title="SLA / 丢包 / RTT 序列均未采集 · cmesh 不采集节点遥测（身份 / 存活 / 端点 / 传输照常上报）"
                            >
                              SLA / 丢包 / RTT {NOT_COLLECTED}
                            </span>
                          ) : (
                            <>
                              <div>
                                <span className={textMutedClass}>SLA: </span>
                                <span className={textMutedClass}>
                                  {t.slaPercent != null ? `${t.slaPercent}%` : NOT_COLLECTED}
                                </span>
                              </div>
                              <div>
                                <span className={textMutedClass}>丢包: </span>
                                <span
                                  className={
                                    t.packetLossPercent != null && t.packetLossPercent > 0.5
                                      ? 'text-amber-500'
                                      : textPrimaryClass
                                  }
                                >
                                  {!m.online
                                    ? '—'
                                    : t.packetLossPercent != null
                                    ? `${t.packetLossPercent}%`
                                    : NOT_COLLECTED}
                                </span>
                              </div>
                              <div className="w-20 text-right">
                                <span className={textMutedClass}>RTT: </span>
                                <span className={`font-bold ${textPrimaryClass}`}>
                                  {!m.online
                                    ? '离线'
                                    : avgRtt != null
                                    ? `${avgRtt}ms`
                                    : NOT_COLLECTED}
                                </span>
                              </div>
                            </>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>

          {/* ================= 4. DRILL-DOWN DRAWER (点击节点展开下钻详情与三路延迟对比曲线) ================= */}
          {selectedDevice &&
            (() => {
              const t =
                telemetryMap[selectedDevice.device_id] || {};
              return (
                <aside
                  className={`w-full xl:w-[440px] shrink-0 rounded-xl overflow-hidden ${cardClass}`}
                >
                  {/* Drawer Header */}
                  <div
                    className={`px-4 py-3 border-b flex items-center justify-between ${dividerClass}`}
                  >
                    <div className="flex items-center gap-2 text-xs font-mono font-bold">
                      <Box className="w-4 h-4 text-sky-500" />
                      <span className={textPrimaryClass}>
                        {t.flag} {memberDisplayName(selectedDevice)} · 节点下钻详情
                      </span>
                    </div>
                    <div className="flex items-center gap-2">
                      <button
                        onClick={() =>
                          onSwitchTo3DCockpit(selectedDevice.zone_id, selectedDevice.device_id)
                        }
                        className={`text-xs hover:underline font-medium flex items-center gap-1 cursor-pointer ${
                          isDark ? 'text-sky-400' : 'text-sky-700'
                        }`}
                      >
                        <Globe className="w-3.5 h-3.5" />
                        <span>3D 定位</span>
                      </button>
                      <button
                        onClick={() => onSelectDevice(null)}
                        className={`text-xs pl-2 border-l cursor-pointer ${dividerClass} ${textMutedClass} hover:${textPrimaryClass}`}
                      >
                        关闭
                      </button>
                    </div>
                  </div>

                  <div className="p-4 space-y-4">
                    {/* Identity & Online Toggle */}
                    <div
                      className={`flex items-start justify-between gap-2 pb-3 border-b ${dividerClass}`}
                    >
                      <div>
                        <div className={`text-[11px] font-mono ${textMutedClass}`}>
                          {selectedDevice.device_id} · {selectedDevice.geo_city}
                        </div>
                        <div className={`text-base font-bold font-mono mt-0.5 ${textPrimaryClass}`}>
                          {memberDisplayName(selectedDevice)}
                        </div>
                        <div className={`text-xs mt-0.5 ${textMutedClass}`}>
                          {t.osDistro && t.kernelArch ? `${t.osDistro} (${t.kernelArch})` : NOT_COLLECTED}
                        </div>
                      </div>
                      <span
                        className={`px-2.5 py-1.5 rounded-lg text-xs font-medium border ${subtleBgClass} ${textMutedClass} cursor-help`}
                        title="此面板只读展示实时名册与连接状态。RTT、消息、文件和远程命令请使用 cmesh CLI；浏览器动作接口尚未提供。"
                      >
                        只读名册
                      </span>
                    </div>

                    {/* Drill-down Multi-Line Chart (3-Route Ping Comparison vs Resource Load) */}
                    <div className={`p-3 rounded-xl space-y-2.5 ${subtleBgClass}`}>
                      <div className="flex items-center justify-between text-xs">
                        <span className={`font-semibold ${textPrimaryClass}`}>
                          {drilldownTab === 'ping_chart' ? '三路 RTT 对比 (ms)' : 'CPU 负载 (%)'}
                        </span>
                        <div className="flex items-center gap-1 text-[11px] font-mono">
                          <button
                            onClick={() => setDrilldownTab('ping_chart')}
                            className={`px-2 py-0.5 rounded-md cursor-pointer ${
                              drilldownTab === 'ping_chart'
                                ? 'bg-sky-500/20 text-sky-500 font-semibold'
                                : textMutedClass
                            }`}
                          >
                            三路延迟
                          </button>
                          <button
                            onClick={() => setDrilldownTab('load_chart')}
                            className={`px-2 py-0.5 rounded-md cursor-pointer ${
                              drilldownTab === 'load_chart'
                                ? 'bg-sky-500/20 text-sky-500 font-semibold'
                                : textMutedClass
                            }`}
                          >
                            CPU 负载
                          </button>
                        </div>
                      </div>

                      {/* SVG Multi-Line Chart */}
                      <div className="pt-1">
                        {drilldownTab === 'ping_chart' ? (
                          <div>
                            <svg viewBox="0 0 320 96" className="w-full h-24 overflow-visible">
                              <line
                                x1="0"
                                y1="20"
                                x2="320"
                                y2="20"
                                stroke="currentColor"
                                strokeOpacity="0.1"
                              />
                              <line
                                x1="0"
                                y1="50"
                                x2="320"
                                y2="50"
                                stroke="currentColor"
                                strokeOpacity="0.1"
                              />
                              <line
                                x1="0"
                                y1="80"
                                x2="320"
                                y2="80"
                                stroke="currentColor"
                                strokeOpacity="0.1"
                              />
                              {selectedDevice.online &&
                                (() => {
                                  const direct = t.pingSeriesDirect ?? [];
                                  const anchor = t.pingSeriesAnchor ?? [];
                                  const relay = t.pingSeriesRelay ?? [];
                                  // No samples means no chart. Drawing a flat
                                  // line at an invented baseline is still a
                                  // fabricated measurement.
                                  if (!direct.length && !anchor.length && !relay.length) {
                                    return null;
                                  }
                                  const maxVal = Math.max(...direct, ...anchor, ...relay, 80);
                                  const toPts = (arr: number[]) =>
                                    arr
                                      .map((v, i) => {
                                        const x = arr.length > 1 ? (i / (arr.length - 1)) * 320 : 0;
                                        const y = 86 - (v / maxVal) * 72;
                                        return `${x.toFixed(1)},${y.toFixed(1)}`;
                                      })
                                      .join(' ');
                                  return (
                                    <>
                                      {direct.length > 0 && (
                                        <polyline
                                          fill="none"
                                          stroke="#10b981"
                                          strokeWidth="2"
                                          points={toPts(direct)}
                                        />
                                      )}
                                      {anchor.length > 0 && (
                                        <polyline
                                          fill="none"
                                          stroke="#0284c7"
                                          strokeWidth="2"
                                          points={toPts(anchor)}
                                        />
                                      )}
                                      {relay.length > 0 && (
                                        <polyline
                                          fill="none"
                                          stroke="#d97706"
                                          strokeWidth="1.75"
                                          strokeDasharray="4 3"
                                          points={toPts(relay)}
                                        />
                                      )}
                                    </>
                                  );
                                })()}
                            </svg>
                            <div className="flex items-center justify-between text-[11px] font-mono tabular-nums pt-1">
                              {/* The three lanes were labelled "欧洲直连 / 香港锚点 /
                                  中继通道" — names from the prototype's fictional
                                  topology, shown for real devices that may be
                                  none of those things. */}
                              <span
                                className={`${textMutedClass} cursor-help`}
                                title="cmesh 只测 RTT，不采集运行时指标"
                              >
                                延迟序列：{t.pingSeriesDirect?.length ? '有样本' : NOT_COLLECTED}
                              </span>
                            </div>
                          </div>
                        ) : (
                          <div>
                            <svg viewBox="0 0 320 96" className="w-full h-24 overflow-visible">
                              <line
                                x1="0"
                                y1="20"
                                x2="320"
                                y2="20"
                                stroke="currentColor"
                                strokeOpacity="0.1"
                              />
                              <line
                                x1="0"
                                y1="50"
                                x2="320"
                                y2="50"
                                stroke="currentColor"
                                strokeOpacity="0.1"
                              />
                              <line
                                x1="0"
                                y1="80"
                                x2="320"
                                y2="80"
                                stroke="currentColor"
                                strokeOpacity="0.1"
                              />
                              {selectedDevice.online &&
                                (t.sparkline?.length ?? 0) > 1 && (
                                  <polyline
                                    fill="none"
                                    stroke="#0284c7"
                                    strokeWidth="2"
                                    points={(t.sparkline ?? [])
                                      .map((v, i) => {
                                        const arr = t.sparkline ?? [];
                                        const x = (i / (arr.length - 1)) * 320;
                                        const y = 86 - (v / 100) * 72;
                                        return `${x.toFixed(1)},${y.toFixed(1)}`;
                                      })
                                      .join(' ')}
                                  />
                                )}
                            </svg>
                            <div
                              className={`flex items-center justify-between text-[11px] font-mono tabular-nums pt-1 ${textMutedClass}`}
                            >
                              <span>Load 1m: {t.load1 ?? NOT_COLLECTED}</span>
                              <span>CPU: {t.cpuPercent != null ? `${t.cpuPercent}%` : NOT_COLLECTED}</span>
                              <span>
                                RAM:{' '}
                                {t.memUsedGb != null && t.memTotalGb != null
                                  ? `${t.memUsedGb.toFixed(1)} / ${t.memTotalGb} GB`
                                  : NOT_COLLECTED}
                              </span>
                            </div>
                          </div>
                        )}
                      </div>
                    </div>

                    {/* 4D Orthogonal State Grid */}
                    <div className="space-y-1.5">
                      <div className={`text-xs font-semibold ${textPrimaryClass}`}>
                        四维正交组网状态（Membership / Liveness / Endpoints / Transport）
                      </div>
                      <div className="grid grid-cols-2 gap-2 text-xs">
                        <div className={`p-2.5 rounded-xl ${subtleBgClass}`}>
                          <div className={`text-[11px] ${textMutedClass}`}>1. 成员关系</div>
                          <div
                            className={`font-mono font-semibold mt-0.5 flex items-center gap-1 ${textPrimaryClass}`}
                          >
                            <CheckCircle2 className="w-3.5 h-3.5 text-sky-500" />
                            <span>在册 (v{meshData.roster_version})</span>
                          </div>
                        </div>
                        <div className={`p-2.5 rounded-xl ${subtleBgClass}`}>
                          <div className={`text-[11px] ${textMutedClass}`}>2. 当前可达性</div>
                          <div
                            className={`font-mono font-semibold mt-0.5 ${
                              selectedDevice.online
                                ? isDark
                                  ? 'text-emerald-400'
                                  : 'text-emerald-700'
                                : textMutedClass
                            }`}
                          >
                            {selectedDevice.online ? '● 在线可达' : '○ 离线 (未移出)'}
                          </div>
                        </div>
                        <div className={`p-2.5 rounded-xl ${subtleBgClass}`}>
                          <div className={`text-[11px] ${textMutedClass}`}>3. 公告入站端点</div>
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
                              ? `${selectedDevice.endpoints.length} 个可用端点`
                              : '◆ 未公告端点'}
                          </div>
                        </div>
                        <div className={`p-2.5 rounded-xl ${subtleBgClass}`}>
                          <div className={`text-[11px] ${textMutedClass}`}>4. 传输通道</div>
                          <div className={`font-mono font-semibold mt-0.5 ${textPrimaryClass}`}>
                            {!selectedDevice.online
                              ? '不可用'
                              : selectedDevice.transport === 'direct'
                              ? 'Direct P2P 直连'
                              : selectedDevice.transport === 'relay'
                              ? 'Anchor Relay 中继'
                              : 'Pending 仅出站'}
                          </div>
                        </div>
                      </div>
                    </div>

                    {/* Browser dashboard is read-only; operations use CLI.
                        The sentence lives on the 只读名册 chip's hover title. */}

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
                            title="成员启动时以签名 announce 上报，面板不代为采集"
                          >
                            运行环境（成员签名自报）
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
                              <span className={textMutedClass}>客户端构建:</span>
                              <span className={textPrimaryClass}>
                                {selectedDevice.container_config.version}
                              </span>
                            </div>
                          )}
                          <div className="flex justify-between">
                            <span className={textMutedClass}>进程权限（实测）:</span>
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
                              {selectedDevice.container_config.root ? 'root 运行' : '非 root（用户态）'}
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
                                {selectedDevice.container_config.cap_net_admin ? '有' : '无'} /{' '}
                                {selectedDevice.container_config.tun_device ? '可开' : '不可开'}
                              </span>
                            </div>
                          )}
                          {selectedDevice.container_config.memory_limit && (
                            <div className="flex justify-between">
                              <span className={textMutedClass}>cgroup 内存上限:</span>
                              <span className={textPrimaryClass}>
                                {selectedDevice.container_config.memory_limit}
                              </span>
                            </div>
                          )}
                          {selectedDevice.container_config.workdir && (
                            <div className="flex justify-between">
                              <span className={textMutedClass}>工作目录:</span>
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
                          <span>状态原因与建议</span>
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
                            <strong>状态原因：</strong>
                            {selectedDevice.diagnostic_reason}
                          </div>
                          <div className={textMutedClass}>
                            <strong>建议动作：</strong>
                            {selectedDevice.diagnostic_suggestion}
                          </div>
                        </div>
                      )}
                    </div>
                  </div>
                </aside>
              );
            })()}
        </div>
      </div>
    </div>
  );
};

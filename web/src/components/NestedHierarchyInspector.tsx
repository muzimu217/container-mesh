import React, { useEffect, useRef, useState } from 'react';
import { MeshApiResponse, MeshMember } from '../data/meshSnapshots';
import { RoomEndpoint, memberDisplayName } from '../data/liveMesh';
import { type PanelLimit, panelRequest, scheduleAt } from '../data/panelRequest';
import { useLang } from '../i18n';
import { cityLabel } from '../data/flag';
import type { RttHistory } from '../data/rtt';
import { RttSparkline } from './DeviceReadings';
import { MemberStatus } from './MemberStatus';
import { RetryNotice } from './RetryNotice';
import {
  Layers,
  Server,
  Box,
  ChevronRight,
  ArrowLeft,
  AlertTriangle,
  CheckCircle2,
  Sliders,
  ShieldCheck,
  ChevronDown,
  ChevronUp,
} from 'lucide-react';

// The body of POST /api/probe (internal/relay/probe_api.go). reachable=false
// carries the dial's failure text in error — the sentence is displayed
// verbatim, never turned into a number.
interface ProbeApiResponse {
  device_id: string;
  reachable: boolean;
  rtt_ms: number;
  measured_at: string;
  error?: string;
}

// formatGiB renders a byte count from the static hardware spec in GiB
// with one decimal. The spec rows only render when the member reported
// them, so this runs on real measurements only — never as filler.
const formatGiB = (bytes: number): string =>
  `${(bytes / (1024 * 1024 * 1024)).toFixed(1)} GiB`;

interface NestedHierarchyInspectorProps {
  meshData: MeshApiResponse;
  history: RttHistory;
  selectedZoneId: string | null;
  selectedDeviceId: string | null;
  onSelectZone: (zoneId: string | null) => void;
  onSelectDevice: (deviceId: string | null) => void;
  /** 当前网络的取数面：探测跟随活动网络，不读全局单例凭证。 */
  roomEndpoint: RoomEndpoint;
  limit: PanelLimit | null;
}

export const NestedHierarchyInspector: React.FC<NestedHierarchyInspectorProps> = ({
  history,
  meshData,
  selectedZoneId,
  selectedDeviceId,
  onSelectZone,
  onSelectDevice,
  roomEndpoint,
  limit,
}) => {
  const { t } = useLang();
  const [rosterFilter, setRosterFilter] = useState<'all' | 'online' | 'offline' | 'no_endpoint'>(
    'all'
  );
  const [showConfigAccordion, setShowConfigAccordion] = useState<boolean>(false);
  const [showDiagnosticsDrawer, setShowDiagnosticsDrawer] = useState<boolean>(false);

  // On-demand probe state. Result and error belong to ONE click on ONE
  // device: selecting another member clears them, so a stale number is
  // never displayed next to the wrong row.
  const [probing, setProbing] = useState<boolean>(false);
  const [probeResult, setProbeResult] = useState<ProbeApiResponse | null>(null);
  const [probeError, setProbeError] = useState<string | null>(null);
  const [probeLimit, setProbeLimit] = useState<PanelLimit | null>(null);
  const cancelProbe = useRef<() => void>(() => {});
  const selectedZone = meshData.zones.find((z) => z.zone_id === selectedZoneId) || null;
  const selectedDevice = meshData.members.find((m) => m.device_id === selectedDeviceId) || null;

  useEffect(() => {
    setProbing(false);
    setProbeResult(null);
    setProbeError(null);
    setProbeLimit(null);
    return () => cancelProbe.current();
  }, [selectedDeviceId, selectedDevice?.online, roomEndpoint.baseUrl, roomEndpoint.token]);

  // runProbe fires one real measurement: the anchor dials this member's
  // announced endpoint over QUIC and times it. A failure is shown as the
  // server's own sentence — the refusal for an endpointless member and a
  // dead endpoint's dial error are both real answers, and inventing a
  // number for either is exactly what this panel must not do.
  const runProbe = () => {
    if (!selectedDevice?.online || probing || limit) return;
    const controller = new AbortController();
    const { signal } = controller;
    let cancelTimer: (() => void) | undefined;
    cancelProbe.current = () => {
      controller.abort();
      cancelTimer?.();
    };
    setProbing(true);
    setProbeResult(null);
    setProbeError(null);
    const attempt = async () => {
      try {
        const res = await panelRequest(roomEndpoint,
          `/api/probe?device=${encodeURIComponent(selectedDevice.device_id)}`, signal);
        if (signal.aborted) return;
        if ('retryAt' in res) {
          setProbeLimit(res);
          cancelTimer = scheduleAt(res.retryAt, attempt);
          return;
        }
        if (res.ok) {
          const data = (await res.json()) as ProbeApiResponse;
          if (signal.aborted) return;
          if (data.reachable) setProbeResult(data);
          else setProbeError(data.error || t('probe.failed'));
        } else {
          const text = (await res.text()).trim();
          if (!signal.aborted) setProbeError(text || `HTTP ${res.status}`);
        }
      } catch (err) {
        if (signal.aborted) return;
        setProbeError(err instanceof Error ? err.message : String(err));
      }
      if (signal.aborted) return;
      setProbeLimit(null);
      setProbing(false);
    };
    attempt();
  };

  const filteredMembers = meshData.members.filter((m) => {
    if (selectedZoneId && m.zone_id !== selectedZoneId) return false;
    if (rosterFilter === 'online') return m.online;
    if (rosterFilter === 'offline') return !m.online;
    if (rosterFilter === 'no_endpoint') return m.endpoints.length === 0;
    return true;
  });

  const renderTransportLabel = (member: MeshMember) => t(member.online ? `detail.${member.transport}` : 'detail.unavailable');







  return (
    <aside className="w-full lg:w-[430px] shrink-0 bg-white border border-slate-200 rounded-lg flex flex-col justify-between overflow-hidden">
      {/* Top Panel Header: Nested Depth Breadcrumb */}
      <div className="px-4 py-3 border-b border-slate-200 bg-slate-50/70 flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-xs font-medium text-slate-700 truncate">
          {!selectedZone && !selectedDevice && (
            <>
              <Layers className="w-4 h-4 text-sky-600 shrink-0" />
              <span className="font-semibold text-slate-900">{t('inspect.overview')}</span>
            </>
          )}
          {selectedZone && !selectedDevice && (
            <>
              <Server className="w-4 h-4 text-sky-600 shrink-0" />
              <span className="font-semibold text-slate-900 truncate">
                2 · {selectedZone.zone_name}
              </span>
            </>
          )}
          {selectedDevice && (
            <>
              <Box className="w-4 h-4 text-sky-600 shrink-0" />
              <span className="font-semibold text-slate-900 font-mono truncate">
                3 · {memberDisplayName(selectedDevice)}
              </span>
            </>
          )}
        </div>

        {(selectedZone || selectedDevice) && (
          <button
            onClick={() => {
              if (selectedDevice) {
                onSelectDevice(null);
              } else {
                onSelectZone(null);
              }
            }}
            className="px-2 py-1 text-xs font-medium text-sky-700 hover:bg-sky-50 rounded flex items-center gap-1 shrink-0 cursor-pointer"
          >
            <ArrowLeft className="w-3.5 h-3.5" />
            <span>{t('map.back')}</span>
          </button>
        )}
      </div>

      {/* Main Scrollable Content Area */}
      <div className="p-4 space-y-4 overflow-y-auto max-h-[620px]">
        {/* ================= LEVEL 1 & 2: COLLECTIVE OVERVIEW & ZONE DRILL-DOWN ================= */}
        {!selectedDevice && (
          <>
            {/* Selected Zone Header (only shown when a Zone is clicked) */}
            {selectedZone && (
              <div className="p-3 bg-slate-50 border border-slate-200 rounded-md text-xs text-slate-600">
                <div className="flex items-center justify-between">
                  <span className="font-semibold text-slate-900">{selectedZone.zone_name}</span>
                  <span className="font-mono text-[11px] text-sky-700">
                    {selectedZone.zone_code}
                  </span>
                </div>
                <div className="text-[11px] font-mono text-slate-500 mt-1">
                  {selectedZone.geo_coord_label} · {selectedZone.environment_type}
                </div>
              </div>
            )}

            {/* Zone Summary Cards (Only shown at Level 1 Root) */}
            {!selectedZone && (
              <div className="space-y-2">
                <div className="flex items-center justify-between text-xs text-slate-500">
                  <span className="font-medium text-slate-700">{t('inspect.regions')}</span>
                  <span className="font-mono">{meshData.zones.length}</span>
                </div>
                <div className="grid grid-cols-1 gap-2">
                  {meshData.zones.map((zone) => {
                    const zMembers = meshData.members.filter((m) => m.zone_id === zone.zone_id);
                    const zOnline = zMembers.filter((m) => m.online).length;
                    return (
                      <button
                        key={zone.zone_id}
                        onClick={() => onSelectZone(zone.zone_id)}
                        title={zone.geo_coord_label}
                        className="w-full text-left p-2.5 rounded-md border border-slate-200 hover:border-sky-500 bg-white transition-all flex items-center justify-between group cursor-pointer"
                      >
                        <div className="min-w-0 pr-2">
                          <div className="text-xs font-semibold text-slate-900 truncate">
                            {zone.zone_name}
                          </div>
                          <div className="text-[11px] font-mono text-slate-500 mt-0.5">
                            {zone.geo_coord_label} · {zone.environment_type}
                          </div>
                        </div>
                        <div className="flex items-center gap-2 shrink-0">
                          <span className="text-xs font-mono font-bold text-slate-900 tabular-nums">
                            {zOnline}/{zMembers.length}
                          </span>
                          <ChevronRight className="w-4 h-4 text-slate-400 group-hover:text-sky-600 group-hover:translate-x-0.5 transition-transform" />
                        </div>
                      </button>
                    );
                  })}
                </div>
              </div>
            )}

            {/* Container Roster List with Interactive Filter Tabs */}
            <div className="space-y-2.5">
              <div className="flex items-center justify-between">
                <span
                  className="text-xs font-medium text-slate-700 cursor-help"
                  title={t('dash.locate')}
                >
                  {selectedZone ? t('inspect.inRegion') : t('inspect.roster')}
                </span>
                <span className="text-[11px] font-mono text-slate-500 tabular-nums">
                  {filteredMembers.length} / {meshData.members.length}
                </span>
              </div>

              {/* Interactive Segmented Filter Control */}
              <div className="flex items-center gap-1 p-1 bg-slate-100 rounded-md">
                {(
                  [
                    { key: 'all', label: t('dash.all') },
                    { key: 'online', label: t('status.online') },
                    { key: 'offline', label: t('status.offline') },
                    { key: 'no_endpoint', label: t('dash.noEndpoint') },
                  ] as const
                ).map((tab) => (
                  <button
                    key={tab.key}
                    onClick={() => setRosterFilter(tab.key)}
                    className={`flex-1 py-1 px-2 text-xs font-medium rounded transition-colors cursor-pointer whitespace-nowrap ${
                      rosterFilter === tab.key
                        ? 'bg-white text-slate-900 shadow-2xs'
                        : 'text-slate-600 hover:text-slate-900'
                    }`}
                  >
                    {tab.label}
                  </button>
                ))}
              </div>

              {/* Container Node Cards (Clean & Minimal — Hover status symbol for meaning) */}
              <div className="space-y-1.5">
                {filteredMembers.map((member) => {
                  return (
                    <div
                      key={member.device_id}
                      onClick={() => {
                        onSelectZone(member.zone_id);
                        onSelectDevice(member.device_id);
                      }}
                      className={`p-2.5 rounded-md border transition-all cursor-pointer group ${
                        !member.online
                          ? 'bg-slate-50/80 border-slate-200 hover:border-slate-400'
                          : 'bg-white border-slate-200 hover:border-sky-500'
                      }`}
                    >
                      <div className="flex items-center justify-between gap-2">
                        <div className="flex items-center gap-2 min-w-0">
                          <MemberStatus member={member} compact />
                          <span className="font-mono text-xs font-semibold text-slate-900 truncate">
                            {memberDisplayName(member)}
                          </span>
                          <span className="text-[11px] font-mono text-slate-500 truncate">
                            {cityLabel(member, t)}
                          </span>
                        </div>

                        <div className="flex items-center gap-2 shrink-0">
                          <span
                            title={`${member.geo_coord_label} · ${member.nat_type_label}`}
                            className={`text-[11px] font-mono ${member.online ? 'text-emerald-700' : 'text-slate-500'}`}
                          >
                            {t(member.online ? 'status.online' : 'status.offline')}
                          </span>
                          <ChevronRight className="w-3.5 h-3.5 text-slate-400 group-hover:text-sky-600" />
                        </div>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          </>
        )}

        {/* ================= LEVEL 3: DEEP CONTAINER / NODE INSPECTOR ================= */}
        {selectedDevice && (
          <div className="space-y-4">
            {/* Primary Device Identity — minimal surface: name, short ID, one
                status chip strip. Every detail lives in a hover title, not on
                the page (owner's 2026-12-09 order: 极简 surface, details on
                hover). The four former 2×2 cards and the endpoints block each
                collapsed into one chip whose title carries their sentences. */}
            <div className="p-3.5 bg-slate-50 border border-slate-200 rounded-md">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <div
                    className="text-xs font-mono text-slate-500 cursor-help"
                    title={`ID: ${selectedDevice.device_id} · ${selectedDevice.geo_coord_label}`}
                  >
                    ID: {selectedDevice.device_id.slice(0, 8)}… · {cityLabel(selectedDevice, t)}
                  </div>
                  <h3 className="text-base font-bold text-slate-900 font-mono mt-0.5">
                    {memberDisplayName(selectedDevice)}
                  </h3>
                  <div className="text-xs text-slate-600 mt-0.5">{selectedDevice.alias}</div>
                </div>
                <span className="px-2.5 py-1.5 rounded text-xs font-medium border border-slate-200 text-slate-500">
                  {t('detail.readOnly')}
                </span>
              </div>

              {/* One-line status strip: four chips, details on hover. */}
              <div className="mt-3 flex flex-wrap items-center gap-1.5 text-[11px] font-mono">
                <span
                  className="px-2 py-1 rounded bg-white border border-slate-200 text-sky-700 font-semibold cursor-help"
                  title={t('detail.rosterHint')}
                >
                  ✓ {t('detail.registered')}
                </span>
                <span
                  className={`px-2 py-1 rounded bg-white border font-semibold cursor-help ${
                    selectedDevice.online
                      ? 'border-emerald-200 text-emerald-700'
                      : 'border-slate-200 text-slate-500'
                  }`}
                  title={
                    selectedDevice.online
                      ? t('status.heartbeat')
                      : `${t('detail.lastSeen')}: ${
                          selectedDevice.last_seen.replace('T', ' ').slice(0, 19) || t('detail.unknown')
                        }`
                  }
                >
                  <MemberStatus member={selectedDevice} />
                </span>
                <span
                  className={`px-2 py-1 rounded bg-white border font-semibold cursor-help ${
                    selectedDevice.endpoints.length > 0
                      ? 'border-slate-200 text-slate-800'
                      : 'border-amber-200 text-amber-700'
                  }`}
                  title={
                    selectedDevice.endpoints.length > 0
                      ? selectedDevice.endpoints.join(', ')
                      : t('status.noEndpointHint')
                  }
                >
                  {selectedDevice.endpoints.length > 0
                    ? `${t('detail.endpoint')} ${selectedDevice.endpoints.length}`
                    : t('dash.noEndpoint')}
                </span>
                <span
                  className="px-2 py-1 rounded bg-white border border-slate-200 text-sky-700 font-semibold cursor-help"
                  title={`${renderTransportLabel(selectedDevice)} · ${selectedDevice.nat_type_label} · ${selectedDevice.active_comm_summary}`}
                >
                  {meshData.is_cached ? t('status.cached') : renderTransportLabel(selectedDevice)}






                </span>
                <span
                  className="ml-auto text-slate-400 cursor-help"
                  title={`v${meshData.roster_version} · ${t('detail.lastSeen')} ${
                    selectedDevice.last_seen.replace('T', ' ').slice(0, 19) || t('detail.unknown')
                  }`}
                >
                  v{meshData.roster_version}
                </span>
              </div>

              {/* Endpoint rows appear only when the member HAS endpoints —
                  the no-endpoint warning lives on the chip's hover. */}
              {selectedDevice.endpoints.length > 0 && (
                <div className="mt-2 space-y-1 font-mono text-[11px]">
                  {selectedDevice.endpoints.map((ep, i) => (
                    <div
                      key={i}
                      className="px-2 py-1 bg-white border border-slate-200 rounded text-slate-800 flex items-center justify-between"
                    >
                      <span>{ep}</span>
                      <span className="text-slate-400">
                        {selectedDevice.online ? 'UDP/QUIC' : t('status.cached')}
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>

            {/* Probe module: the member's OWN measured anchor round-trip.
                Every online member heartbeats its anchor, so this number
                exists for every online row — a real measurement from a real
                exchange (send → ACK, the member's clock), one beat stale by
                construction and labelled as such. An absent key means the
                first heartbeat has not finished; the module says so instead
                of inventing a number.
                The 立即探测 button is the operator's "measure it again NOW,
                from HERE": POST /api/probe makes the anchor dial this
                member's announced endpoint over QUIC and time it. A refused
                probe (endpointless member, dead endpoint) shows the
                server's own sentence — never a substitute number. */}
            {selectedDevice.online && (
              <div className="p-3 border border-slate-200 rounded-md bg-white">
                <div className="flex items-center justify-between text-xs font-semibold text-slate-800">
                  <span>{t('probe.title')}</span>
                  <span className="text-[10px] font-mono text-slate-400">
                    {t('probe.heartbeat')}
                  </span>
                </div>
                {typeof selectedDevice.rtt_micros === 'number' && selectedDevice.rtt_micros > 0 ? (
                  <div className="mt-1.5 flex items-baseline gap-2">
                    <span className="font-mono text-xl font-bold text-slate-900">
                      {(selectedDevice.rtt_micros / 1000).toFixed(1)}
                    </span>
                    <span className="text-xs text-slate-500">ms</span>
                    <span
                      className="text-[10px] font-mono text-slate-400 cursor-help"
                      title={t('probe.raw', { value: selectedDevice.rtt_micros })}
                    >
                      ({selectedDevice.rtt_micros} µs)
                    </span>
                  </div>
                ) : (
                  <div
                    className="mt-1.5 text-[11px] text-slate-500 cursor-help"
                    title={t('probe.initial')}
                  >
                    {t('probe.none')}
                  </div>
                )}
<div className="mt-3 text-slate-700"><RttSparkline member={selectedDevice} history={history} /></div>
                {/* On-demand probe: one click, one real anchor-side dial.
                    Disabled while a probe is in flight — one measurement at
                    a time, on the server as well (it refuses a second
                    concurrent probe). */}
                <div className="mt-2.5 pt-2.5 border-t border-slate-100">
                  <div className="flex items-center justify-between gap-2">
                    <button
                      onClick={runProbe}
                      disabled={probing || !!limit}
                      title={t('probe.hint')}
                      className={`px-2.5 py-1.5 rounded text-xs font-medium border transition-colors cursor-pointer shrink-0 ${
                        probing || limit
                          ? 'bg-slate-100 border-slate-200 text-slate-400 cursor-not-allowed'
                          : 'bg-sky-50 border-sky-200 text-sky-700 hover:bg-sky-100'
                      }`}
                    >
                      {t(probeLimit ? 'probe.waiting' : probing ? 'probe.running' : 'probe.start')}
                    </button>
                    {probeResult && (
                      <span className="text-[10px] font-mono text-slate-400 cursor-help truncate">
                        {t('probe.anchor')} · {probeResult.measured_at.replace('T', ' ').slice(0, 19)}
                      </span>
                    )}
                  </div>
                  {probeResult && (
                    <div className="mt-1.5 flex items-baseline gap-2">
                      <span className="font-mono text-xl font-bold text-slate-900">
                        {probeResult.rtt_ms.toFixed(1)}
                      </span>
                      <span className="text-xs text-slate-500">ms</span>
                      <span
                        className="text-[10px] font-mono text-slate-400 cursor-help"
                        title={t('probe.hint')}
                      >
                        {t('probe.anchor')}
                      </span>
                    </div>
                  )}
                  {probeLimit && (
                    <div className="mt-1.5 text-[11px] text-amber-700">
                      <RetryNotice limit={probeLimit} />
                    </div>
                  )}
                  {probeError && (
                    <div className="mt-1.5 text-[11px] text-amber-700 break-words">
                      {probeError}
                    </div>
                  )}
                </div>
              </div>
            )}

            {/* Nested Accordion: Deep Container Environment & Zero-Privilege Spec.
                ★ RENDERS ONLY WHEN THE MEMBER REPORTED ITS ENVIRONMENT. The
                member's signed announce carries a self-report of the facts its
                own process can read (build version, runtime detection, uid,
                capabilities, cgroup memory limit, working directory, and the
                machine's static hardware spec: hostname, cores, total memory,
                state-directory disk — read once at join); a member
                without one gets NO block at all — never rows of 未采集. The
                fields that cannot be honestly collected from inside a member
                (image name, CPU quota) have no row: they were deleted from the
                schema, not hidden. Every row below renders only when its key
                arrived. */}
            {selectedDevice.container_config && (
            <div className="border border-slate-200 rounded-md overflow-hidden bg-white">
              <button
                onClick={() => setShowConfigAccordion(!showConfigAccordion)}
                className="w-full px-3 py-2.5 bg-slate-50 hover:bg-slate-100 flex items-center justify-between text-xs font-semibold text-slate-800 transition-colors cursor-pointer"
              >
                <span className="flex items-center gap-1.5">
                  <Sliders className="w-3.5 h-3.5 text-sky-600" />
                  <span
                    className="cursor-help"
                    title={t('env.hint')}
                  >
                    {t('env.title')}
                  </span>
                </span>
                {showConfigAccordion ? (
                  <ChevronUp className="w-4 h-4 text-slate-500" />
                ) : (
                  <ChevronDown className="w-4 h-4 text-slate-500" />
                )}
              </button>

              {showConfigAccordion && (
                <div className="p-3 space-y-2 text-xs border-t border-slate-200 font-mono bg-white">
                  <div className="grid grid-cols-2 gap-2">
                    {selectedDevice.container_config.version && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.build')}</span>
                        <span className="text-slate-800 truncate block">
                          {selectedDevice.container_config.version}
                        </span>
                      </div>
                    )}
                    {selectedDevice.container_config.runtime && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.runtime')}</span>
                        <span className="text-slate-800">
                          {selectedDevice.container_config.runtime || t('env.bare')}
                        </span>
                      </div>
                    )}
                    <div>
                      <span className="text-slate-400 block text-[10px]">{t('env.privileges')}</span>
                      <span className={`font-semibold ${selectedDevice.container_config.root ? 'text-amber-700' : 'text-emerald-700'}`}>
                        {selectedDevice.container_config.root ? t('env.root') : t('env.user')}
                      </span>
                    </div>
                    {'cap_net_admin' in selectedDevice.container_config && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.kernel')}</span>
                        <span className={`font-semibold ${selectedDevice.container_config.cap_net_admin ? 'text-amber-700' : 'text-emerald-700'}`}>
                          CAP_NET_ADMIN: {selectedDevice.container_config.cap_net_admin ? t('env.yes') : t('env.no')} · TUN: {selectedDevice.container_config.tun_device ? t('env.enabled') : t('env.disabled')}
                        </span>
                      </div>
                    )}
                    {selectedDevice.container_config.OS_arch && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.target')}</span>
                        <span className="text-slate-800">
                          {selectedDevice.container_config.OS_arch}
                        </span>
                      </div>
                    )}
                    {selectedDevice.container_config.memory_limit && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.limit')}</span>
                        <span className="text-slate-800">
                          {selectedDevice.container_config.memory_limit}
                        </span>
                      </div>
                    )}
                    {selectedDevice.container_config.hostname && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.host')}</span>
                        <span className="text-slate-800 truncate block">
                          {selectedDevice.container_config.hostname}
                        </span>
                      </div>
                    )}
                    {selectedDevice.container_config.cpu_cores !== undefined && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.cores')}</span>
                        <span className="text-slate-800">
                          {selectedDevice.container_config.cpu_cores}
                        </span>
                      </div>
                    )}
                    {selectedDevice.container_config.mem_total_bytes !== undefined && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.memory')}</span>
                        <span className="text-slate-800">
                          {formatGiB(selectedDevice.container_config.mem_total_bytes)}
                        </span>
                      </div>
                    )}
                    {selectedDevice.container_config.disk_total_bytes !== undefined && (
                      <div>
                        <span className="text-slate-400 block text-[10px]">{t('env.disk')}</span>
                        <span className="text-slate-800">
                          {formatGiB(selectedDevice.container_config.disk_total_bytes)}
                        </span>
                      </div>
                    )}
                  </div>
                  {selectedDevice.container_config.workdir && (
                    <div className="pt-1.5 border-t border-slate-100 text-[11px] text-slate-600">
                      {t('env.path')}: {selectedDevice.container_config.workdir}
                    </div>
                  )}
                </div>
              )}
            </div>
            )}

            {/* Verified Userspace Operations Workbench (Message, File, RTT, Controlled Command) */}
            <div className="p-3 border border-slate-200 rounded-md bg-white space-y-3">
              <div className="flex items-center justify-between">
                <span
                  className="text-xs font-semibold text-slate-800 flex items-center gap-1.5 cursor-help"
                  title={t('inspect.cli')}
                >
                  <ShieldCheck className="w-4 h-4 text-sky-600" />
                  <span>{t('inspect.actions')}</span>
                </span>
                <span className="text-[11px] font-mono text-slate-400">{t('inspect.plane')}</span>
              </div>
            </div>
          </div>
        )}
      </div>

      {/* On-Demand Collapsible Network Diagnostics Drawer (Chapter 8.5 Requirement) */}
      <div className="border-t border-slate-200 bg-slate-50">
        <button
          onClick={() => setShowDiagnosticsDrawer(!showDiagnosticsDrawer)}
          className="w-full px-4 py-2.5 flex items-center justify-between text-xs font-medium text-slate-700 hover:text-slate-900 cursor-pointer"
        >
          <span className="flex items-center gap-2">
            <span>
              {t('inspect.diagnostics')}
            </span>
            {meshData.is_cached && (
              <span className="text-amber-700 font-mono font-semibold">▲ {t('status.cached')}</span>
            )}
          </span>
          {showDiagnosticsDrawer ? (
            <ChevronDown className="w-4 h-4 text-slate-500" />
          ) : (
            <ChevronUp className="w-4 h-4 text-slate-500" />
          )}
        </button>

        {showDiagnosticsDrawer && (
          <div className="px-4 pb-3.5 pt-1 border-t border-slate-200/70 space-y-2 text-xs text-slate-600 font-mono">
            <div className="grid grid-cols-2 gap-2 bg-white p-2.5 rounded border border-slate-200">
              <div>
                <span className="text-slate-400 block text-[10px]">{t('inspect.discovery')}</span>
                <span
                  className={
                    !limit && meshData.discovery_status === 'connected'
                      ? 'text-emerald-700 font-semibold'
                      : 'text-amber-700 font-semibold'
                  }
                >
                  {limit ? t('status.rateLimited') : meshData.discovery_status === 'connected'
                    ? t('inspect.connected')
                    : t('inspect.disconnected')}
                </span>
              </div>
              <div>
                <span className="text-slate-400 block text-[10px]">{t('inspect.source')}</span>
                <span className="text-slate-800 font-semibold">
                  {meshData.is_cached ? t('status.cached') : '/api/mesh'}
                </span>
              </div>
              <div>
                <span className="text-slate-400 block text-[10px]">{t('inspect.time')}</span>
                <span className="text-slate-800">
                  {meshData.generated_at.replace('T', ' ').slice(0, 19)}
                </span>
              </div>
              <div>
                <span className="text-slate-400 block text-[10px]">{t('inspect.retry')}</span>
                <span className="text-slate-800">
                  {limit ? <RetryNotice limit={limit} /> : meshData.retry_in_seconds
                    ? t('banner.retryIn', { seconds: meshData.retry_in_seconds })
                    : t('inspect.noRetry')}
                </span>
              </div>
            </div>

            {selectedDevice && (
              <div className="p-2.5 bg-white rounded border border-slate-200 font-sans">
                <div className="font-semibold text-slate-800 mb-0.5">
                  {t('diag.title')} · {memberDisplayName(selectedDevice)}
                </div>
                <p className="text-slate-600 leading-relaxed">{selectedDevice.diagnostic_reason}</p>
              </div>
            )}
          </div>
        )}
      </div>
    </aside>
  );
};

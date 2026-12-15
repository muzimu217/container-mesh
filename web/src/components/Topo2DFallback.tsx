import React, { useMemo } from 'react';
import { AlertTriangle, Layers } from 'lucide-react';
import type { MeshMember, MeshZone } from '../data/meshSnapshots';
import { memberDisplayName } from '../data/liveMesh';
import { cityLabel } from '../data/flag';
import { useLang } from '../i18n';

interface Topo2DFallbackProps {
  zones: MeshZone[];
  members: MeshMember[];
  selectedTeamId?: string | null;
  isCached?: boolean;
  selectedZoneId: string | null;
  selectedDeviceId: string | null;
  onSelectZone: (zoneId: string | null) => void;
  onSelectDevice: (deviceId: string | null) => void;
  activeCommEvent?: { fromId: string; toId: string; label: string } | null;
  resolvedDark?: boolean;
}

interface NodePosition {
  x: number;
  y: number;
}

type EdgeKind = 'direct' | 'relay' | 'anchor' | 'cached';

interface TopologyEdge {
  id: string;
  sourceId: string;
  targetId: string;
  kind: EdgeKind;
}

const VIEW_WIDTH = 960;
const VIEW_HEIGHT = 600;
const CENTER_X = VIEW_WIDTH / 2;
const CENTER_Y = VIEW_HEIGHT / 2;

function clipLabel(value: string, maxLength = 15): string {
  if (value.length <= maxLength) return value;
  return `${value.slice(0, maxLength - 1)}…`;
}

function computeNodePositions(members: MeshMember[]): Map<string, NodePosition> {
  const positions = new Map<string, NodePosition>();
  if (members.length === 0) return positions;
  if (members.length === 1) {
    positions.set(members[0].device_id, { x: CENTER_X, y: CENTER_Y });
    return positions;
  }

  const placeRing = (
    items: MeshMember[],
    radius: number,
    startAngle: number,
    stagger = 0
  ) => {
    items.forEach((member, index) => {
      const angle = startAngle + (index / items.length) * Math.PI * 2;
      const ringRadius = radius + (stagger > 0 && index % 2 === 1 ? stagger : 0);
      positions.set(member.device_id, {
        x: CENTER_X + Math.cos(angle) * ringRadius,
        y: CENTER_Y + Math.sin(angle) * ringRadius,
      });
    });
  };

  const anchors = members.filter((member) => member.is_anchor);
  const regular = members.filter((member) => !member.is_anchor);

  if (anchors.length > 0) {
    if (anchors.length === 1) {
      positions.set(anchors[0].device_id, { x: CENTER_X, y: CENTER_Y });
    } else {
      const anchorRadius = regular.length > 0 ? 112 : Math.min(220, 90 + anchors.length * 14);
      placeRing(anchors, anchorRadius, -Math.PI / 2);
    }
    if (regular.length > 0) {
      const outerRadius = regular.length <= 8 ? 208 : 232;
      placeRing(regular, outerRadius, -Math.PI / 2, regular.length > 10 ? 30 : 0);
    }
  } else {
    const outerRadius = members.length <= 2 ? 175 : members.length <= 8 ? 205 : 232;
    placeRing(members, outerRadius, -Math.PI / 2, members.length > 10 ? 30 : 0);
  }

  return positions;
}

function edgeStroke(kind: EdgeKind, isDark: boolean): string {
  if (kind === 'direct') return isDark ? '#34d399' : '#059669';
  if (kind === 'anchor') return isDark ? '#38bdf8' : '#0284c7';
  return isDark ? '#fbbf24' : '#d97706';
}

export const Topo2DFallback: React.FC<Topo2DFallbackProps> = ({
  zones,
  members,
  selectedTeamId,
  isCached = false,
  selectedZoneId,
  selectedDeviceId,
  onSelectZone,
  onSelectDevice,
  activeCommEvent,
  resolvedDark = true,
}) => {
  const { t } = useLang();

  const visibleMembers = useMemo(() => {
    const teamFilter = selectedTeamId ?? 'all';
    if (teamFilter === 'all') return members;
    if (teamFilter === '__unassigned__') return members.filter((member) => !member.team_id);
    return members.filter((member) => member.team_id === teamFilter);
  }, [members, selectedTeamId]);

  const zoneNames = useMemo(
    () => new Map(zones.map((zone) => [zone.zone_id, zone.zone_name])),
    [zones]
  );

  const visibleById = useMemo(
    () => new Map(visibleMembers.map((member) => [member.device_id, member])),
    [visibleMembers]
  );

  const edges = useMemo<TopologyEdge[]>(() => {
    const seen = new Set<string>();
    const next: TopologyEdge[] = [];

    for (const member of visibleMembers) {
      if (!member.online) continue;
      for (const peerId of member.peers_connected ?? []) {
        if (peerId === member.device_id) continue;
        const peer = visibleById.get(peerId);
        if (!peer || !peer.online) continue;

        const [sourceId, targetId] =
          member.device_id < peerId
            ? [member.device_id, peerId]
            : [peerId, member.device_id];
        const id = `${sourceId}::${targetId}`;
        if (seen.has(id)) continue;
        seen.add(id);

        const relayOrNoEndpoint =
          member.transport === 'relay' ||
          peer.transport === 'relay' ||
          member.transport === 'pending' ||
          peer.transport === 'pending' ||
          member.endpoints.length === 0 ||
          peer.endpoints.length === 0;
        const directP2P = !member.is_anchor && !peer.is_anchor && !relayOrNoEndpoint;
        const kind: EdgeKind = isCached
          ? 'cached'
          : relayOrNoEndpoint
          ? 'relay'
          : directP2P
          ? 'direct'
          : 'anchor';

        next.push({ id, sourceId, targetId, kind });
      }
    }

    return next;
  }, [visibleMembers, visibleById, isCached]);

  const positions = useMemo(() => computeNodePositions(visibleMembers), [visibleMembers]);
  const selectedMember = selectedDeviceId
    ? members.find((member) => member.device_id === selectedDeviceId) ?? null
    : null;

  const textPrimary = resolvedDark ? 'text-slate-100' : 'text-slate-900';
  const textMuted = resolvedDark ? 'text-slate-400' : 'text-slate-600';
  const panelBorder = resolvedDark ? 'border-white/[0.10]' : 'border-slate-200/90';
  const labelFill = resolvedDark ? '#e2e8f0' : '#0f172a';
  const labelHalo = resolvedDark ? '#060B16' : '#E6EFF8';
  const selectionStroke = resolvedDark ? '#38bdf8' : '#0284c7';
  const nodeHalo = resolvedDark ? '#060B16' : '#E6EFF8';
  const gridColor = resolvedDark ? 'rgba(148, 163, 184, 0.20)' : 'rgba(71, 85, 105, 0.16)';

  const selectMember = (member: MeshMember) => {
    onSelectZone(member.zone_id);
    onSelectDevice(member.device_id);
  };

  return (
    <div
      data-testid="topo-2d-fallback"
      className={`relative w-full h-full min-h-[540px] overflow-hidden flex flex-col border rounded-xl transition-colors duration-500 ${
        resolvedDark
          ? 'bg-[#060B16] border-white/[0.12] shadow-2xl text-slate-100'
          : 'bg-[#E6EFF8] border-slate-200/90 shadow-lg text-slate-900'
      }`}
    >
      <div
        role="status"
        data-testid="topo-2d-fallback-notice"
        className={`relative z-10 flex items-center gap-2 px-4 py-2 text-xs border-b ${panelBorder} ${
          resolvedDark ? 'bg-amber-500/10 text-amber-200' : 'bg-amber-50 text-amber-800'
        }`}
      >
        <AlertTriangle className="w-4 h-4 shrink-0 text-amber-500" />
        <span>{t('topo.fallbackNotice')}</span>
      </div>

      <div
        className={`relative z-10 flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 border-b ${panelBorder} ${
          resolvedDark ? 'bg-slate-950/55' : 'bg-white/75'
        }`}
      >
        <div className={`flex items-center gap-2 text-xs font-semibold ${textPrimary}`}>
          <Layers className="w-4 h-4 text-sky-500" />
          <span>{t('dash.topology')}</span>
        </div>
        <div
          role="group"
          aria-label={t('status.legend')}
          className={`flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] font-medium ${textMuted}`}
        >
          <span className="inline-flex items-center gap-1">
            <i className="size-2 border border-current rounded-[1px]" />
            {t('topo.relayNode')}
          </span>
          <span className="inline-flex items-center gap-1">
            <i className="size-2 border border-current rounded-full" />
            {t('topo.regularNode')}
          </span>
          <span className="inline-flex items-center gap-1">
            <i className="size-2 rounded-full bg-emerald-500" />
            {t('status.online')}
          </span>
          <span className="inline-flex items-center gap-1">
            <i className="size-2 rounded-full bg-slate-400" />
            {t('status.offline')}
          </span>
        </div>
      </div>

      <div className="relative z-10 flex-1 min-h-[420px] overflow-hidden">
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 opacity-30"
          style={{
            backgroundImage: `radial-gradient(${gridColor} 1px, transparent 1px)`,
            backgroundSize: '26px 26px',
          }}
        />

        {visibleMembers.length === 0 ? (
          <div className={`absolute inset-0 flex items-center justify-center text-xs ${textMuted}`}>
            {t('lite.empty')}
          </div>
        ) : (
          <svg
            role="group"
            aria-label={t('dash.topology')}
            viewBox={`0 0 ${VIEW_WIDTH} ${VIEW_HEIGHT}`}
            preserveAspectRatio="xMidYMid meet"
            className="relative h-full w-full min-h-[420px]"
          >
            {edges.map((edge) => {
              const source = positions.get(edge.sourceId);
              const target = positions.get(edge.targetId);
              if (!source || !target) return null;

              const isActive = Boolean(
                activeCommEvent &&
                  ((activeCommEvent.fromId === edge.sourceId &&
                    activeCommEvent.toId === edge.targetId) ||
                    (activeCommEvent.fromId === edge.targetId &&
                      activeCommEvent.toId === edge.sourceId))
              );
              const color = edgeStroke(edge.kind, resolvedDark);
              const sourceMember = visibleById.get(edge.sourceId);
              const targetMember = visibleById.get(edge.targetId);

              return (
                <g key={edge.id}>
                  <title>
                    {sourceMember && targetMember
                      ? `${memberDisplayName(sourceMember)} ↔ ${memberDisplayName(targetMember)}`
                      : edge.id}
                  </title>
                  {isActive && (
                    <line
                      x1={source.x}
                      y1={source.y}
                      x2={target.x}
                      y2={target.y}
                      stroke={color}
                      strokeWidth={7}
                      strokeLinecap="round"
                      opacity={0.18}
                    />
                  )}
                  <line
                    x1={source.x}
                    y1={source.y}
                    x2={target.x}
                    y2={target.y}
                    stroke={color}
                    strokeWidth={isActive ? 2.8 : 1.8}
                    strokeLinecap="round"
                    strokeDasharray={edge.kind === 'cached' ? '6 6' : undefined}
                    opacity={edge.kind === 'cached' ? 0.65 : isActive ? 1 : 0.72}
                  />
                </g>
              );
            })}

            {visibleMembers.map((member) => {
              const position = positions.get(member.device_id);
              if (!position) return null;

              const isSelected = selectedDeviceId === member.device_id;
              const isZoneSelected = selectedZoneId === member.zone_id && !selectedDeviceId;
              const fill = member.online
                ? resolvedDark
                  ? '#10b981'
                  : '#059669'
                : resolvedDark
                ? '#64748b'
                : '#94a3b8';
              const displayName = memberDisplayName(member);

              return (
                <g
                  key={member.device_id}
                  role="button"
                  tabIndex={0}
                  aria-label={`${displayName} · ${t(
                    member.is_anchor ? 'topo.relayNode' : 'topo.regularNode'
                  )} · ${t(member.online ? 'status.online' : 'status.offline')}`}
                  aria-pressed={isSelected}
                  onClick={() => selectMember(member)}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter' || event.key === ' ') {
                      event.preventDefault();
                      selectMember(member);
                    }
                  }}
                  className="cursor-pointer focus:outline-none"
                >
                  <title>
                    {`${displayName} · ${t(
                      member.is_anchor ? 'topo.relayNode' : 'topo.regularNode'
                    )} · ${t(member.online ? 'status.online' : 'status.offline')} · ${member.device_id}`}
                  </title>

                  {(isSelected || isZoneSelected) && (
                    member.is_anchor ? (
                      <rect
                        x={position.x - 16}
                        y={position.y - 16}
                        width={32}
                        height={32}
                        rx={5}
                        fill="none"
                        stroke={selectionStroke}
                        strokeWidth={isSelected ? 2.4 : 1.2}
                        opacity={isSelected ? 0.95 : 0.45}
                      />
                    ) : (
                      <circle
                        cx={position.x}
                        cy={position.y}
                        r={15}
                        fill="none"
                        stroke={selectionStroke}
                        strokeWidth={isSelected ? 2.4 : 1.2}
                        opacity={isSelected ? 0.95 : 0.45}
                      />
                    )
                  )}

                  {member.is_anchor ? (
                    <rect
                      x={position.x - 8}
                      y={position.y - 8}
                      width={16}
                      height={16}
                      rx={2}
                      fill={fill}
                      stroke={nodeHalo}
                      strokeWidth={2}
                    />
                  ) : (
                    <circle
                      cx={position.x}
                      cy={position.y}
                      r={8}
                      fill={fill}
                      stroke={nodeHalo}
                      strokeWidth={2}
                    />
                  )}

                  <text
                    x={position.x}
                    y={position.y + 26}
                    textAnchor="middle"
                    fontSize={12}
                    fontWeight={isSelected || isZoneSelected ? 700 : 500}
                    fill={labelFill}
                    stroke={labelHalo}
                    strokeWidth={3}
                    style={{ paintOrder: 'stroke' }}
                    className="pointer-events-none select-none font-mono"
                  >
                    {clipLabel(displayName)}
                  </text>
                </g>
              );
            })}
          </svg>
        )}
      </div>

      {activeCommEvent && (
        <div
          className={`relative z-10 mx-4 mb-2 flex items-center gap-2 rounded-md px-3 py-2 text-xs font-mono ${
            resolvedDark ? 'bg-sky-950 text-sky-200' : 'bg-sky-50 text-sky-800'
          }`}
        >
          <span className="size-1.5 rounded-full bg-sky-500" />
          <span>{activeCommEvent.label}</span>
        </div>
      )}

      {selectedMember && (
        <div
          aria-live="polite"
          data-testid="topo2d-selected-info"
          className={`relative z-10 flex flex-wrap items-center gap-x-4 gap-y-1.5 border-t px-4 py-3 text-[11px] ${
            resolvedDark ? 'border-white/10 bg-slate-950/60' : 'border-slate-200 bg-white/85'
          }`}
        >
          <span className={`font-mono text-xs font-bold ${textPrimary}`}>
            {memberDisplayName(selectedMember)}
          </span>
          <span className="inline-flex items-center gap-1">
            <i
              className={`size-2 border border-current ${
                selectedMember.is_anchor ? 'rounded-[1px]' : 'rounded-full'
              }`}
            />
            {t(selectedMember.is_anchor ? 'topo.relayNode' : 'topo.regularNode')}
          </span>
          <span
            className={
              selectedMember.online
                ? resolvedDark
                  ? 'text-emerald-400'
                  : 'text-emerald-700'
                : textMuted
            }
          >
            {t(selectedMember.online ? 'status.online' : 'status.offline')}
          </span>
          <span className={textMuted}>{cityLabel(selectedMember, t)}</span>
          <span className={textMuted}>
            {zoneNames.get(selectedMember.zone_id) ?? selectedMember.zone_name}
          </span>
          <span className={`font-mono ${textMuted}`} title={selectedMember.device_id}>
            {t('lite.id')}: {clipLabel(selectedMember.device_id, 24)}
          </span>
          <span className={textMuted}>
            {selectedMember.endpoints.length > 0
              ? t('server.announced', { count: selectedMember.endpoints.length })
              : t('status.noEndpoint')}
          </span>
          <button
            type="button"
            onClick={() => {
              onSelectDevice(null);
              onSelectZone(null);
            }}
            className={`ml-auto rounded px-2 py-1 text-[11px] font-medium cursor-pointer ${
              resolvedDark
                ? 'text-slate-300 hover:bg-white/10'
                : 'text-slate-600 hover:bg-slate-200/70'
            }`}
          >
            {t('common.close')}
          </button>
        </div>
      )}
    </div>
  );
};

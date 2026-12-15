import React, { useMemo, useState } from 'react';
import { AlertTriangle, Layers, Map as MapIcon, Network } from 'lucide-react';
import type { MeshMember, MeshZone } from '../data/meshSnapshots';
import { memberDisplayName } from '../data/liveMesh';
import { cityLabel, hasReportedLocation } from '../data/flag';
import { getBlueMarbleTextureUrl, loadCountryRings } from './earthTextureData';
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

interface MapNodePosition extends NodePosition {
  lng: number;
  lat: number;
}

interface MapLabelPlacement {
  x: number;
  y: number;
  textAnchor: 'start' | 'middle' | 'end';
}

interface LabelBox {
  x: number;
  y: number;
  width: number;
  height: number;
}

type ViewMode = 'map' | 'graph';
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

// Equirectangular projection keeps the map at its natural 2:1 aspect ratio so
// one degree of longitude and one degree of latitude use the same scale.
const MAP_WIDTH = 960;
const MAP_HEIGHT = 480;
const MAP_COUNTRY_TOLERANCE_DEG = 0.15;

const GRATICULE_LONGITUDES = [-150, -120, -90, -60, -30, 30, 60, 90, 120, 150];
const GRATICULE_LATITUDES = [-60, -30, 30, 60];

let cachedWorldLandPath: string | null = null;

function projectMapX(lng: number): number {
  return ((lng + 180) / 360) * MAP_WIDTH;
}

function projectMapY(lat: number): number {
  return ((90 - lat) / 180) * MAP_HEIGHT;
}

function projectMapPoint(lng: number, lat: number): MapNodePosition {
  return { x: projectMapX(lng), y: projectMapY(lat), lng, lat };
}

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

function getWorldLandPath(): string {
  if (cachedWorldLandPath !== null) return cachedWorldLandPath;

  const polygons = loadCountryRings(MAP_COUNTRY_TOLERANCE_DEG);
  const parts: string[] = [];

  for (const polygon of polygons) {
    for (const ring of polygon) {
      let path = '';
      for (let i = 0; i < ring.length; i++) {
        const [lng, lat] = ring[i];
        const x = projectMapX(lng).toFixed(1);
        const y = projectMapY(lat).toFixed(1);
        // A ring crossing the antimeridian must be split instead of drawing a
        // chord through the middle of the map.
        if (i === 0 || Math.abs(lng - ring[i - 1][0]) > 180) {
          if (i > 0) path += 'Z';
          path += `M${x} ${y}`;
        } else {
          path += `L${x} ${y}`;
        }
      }
      if (path) parts.push(`${path}Z`);
    }
  }

  cachedWorldLandPath = parts.join('');
  return cachedWorldLandPath;
}

function greatCirclePath(source: MapNodePosition, target: MapNodePosition): string {
  const toRad = Math.PI / 180;
  const lat1 = source.lat * toRad;
  const lng1 = source.lng * toRad;
  const lat2 = target.lat * toRad;
  const lng2 = target.lng * toRad;

  const x1 = Math.cos(lat1) * Math.cos(lng1);
  const y1 = Math.cos(lat1) * Math.sin(lng1);
  const z1 = Math.sin(lat1);
  const x2 = Math.cos(lat2) * Math.cos(lng2);
  const y2 = Math.cos(lat2) * Math.sin(lng2);
  const z2 = Math.sin(lat2);

  const dot = Math.max(-1, Math.min(1, x1 * x2 + y1 * y2 + z1 * z2));
  const omega = Math.acos(dot);
  const straight = `M${source.x.toFixed(1)} ${source.y.toFixed(1)}L${target.x.toFixed(1)} ${target.y.toFixed(1)}`;

  if (omega < 1e-5 || Math.PI - omega < 1e-5) return straight;

  const sinOmega = Math.sin(omega);
  const steps = Math.max(12, Math.min(72, Math.ceil(omega / (Math.PI / 36))));
  let path = `M${source.x.toFixed(1)} ${source.y.toFixed(1)}`;
  let previousLng = source.lng;
  let previousX = source.x;

  for (let i = 1; i <= steps; i++) {
    const t = i / steps;
    const a = Math.sin((1 - t) * omega) / sinOmega;
    const b = Math.sin(t * omega) / sinOmega;
    const x = a * x1 + b * x2;
    const y = a * y1 + b * y2;
    const z = a * z1 + b * z2;
    const lat = Math.atan2(z, Math.hypot(x, y)) / toRad;
    const lng = Math.atan2(y, x) / toRad;
    const px = projectMapX(lng);
    const py = projectMapY(lat);
    const wrapped = Math.abs(lng - previousLng) > 180 || Math.abs(px - previousX) > MAP_WIDTH / 2;

    path += `${wrapped ? 'M' : 'L'}${px.toFixed(1)} ${py.toFixed(1)}`;
    previousLng = lng;
    previousX = px;
  }

  return path;
}

function estimateLabelWidth(label: string): number {
  let width = 0;
  for (const char of label) {
    width += /[\u2E80-\u9FFF\uAC00-\uD7AF\uF900-\uFAFF]/.test(char) ? 11.5 : 6.4;
  }
  return width;
}

function boxesOverlap(a: LabelBox, b: LabelBox, padding = 0): boolean {
  return (
    a.x - padding < b.x + b.width &&
    a.x + a.width + padding > b.x &&
    a.y - padding < b.y + b.height &&
    a.y + a.height + padding > b.y
  );
}

function computeMapLabelPlacements(
  members: MeshMember[],
  positions: Map<string, MapNodePosition>
): Map<string, MapLabelPlacement> {
  const placements = new Map<string, MapLabelPlacement>();
  const occupied: Array<{ box: LabelBox; kind: 'node' | 'label' }> = [];

  for (const position of positions.values()) {
    occupied.push({
      box: { x: position.x - 8, y: position.y - 8, width: 16, height: 16 },
      kind: 'node',
    });
  }

  const sorted = [...members].sort((a, b) => {
    const pa = positions.get(a.device_id);
    const pb = positions.get(b.device_id);
    return (pa?.y ?? 0) - (pb?.y ?? 0) || (pa?.x ?? 0) - (pb?.x ?? 0);
  });

  for (const member of sorted) {
    const position = positions.get(member.device_id);
    if (!position) continue;

    const label = clipLabel(memberDisplayName(member), 18);
    const width = estimateLabelWidth(label);
    const height = 13;
    const candidates: MapLabelPlacement[] = [
      { x: position.x + 12, y: position.y + 4, textAnchor: 'start' },
      { x: position.x - 12, y: position.y + 4, textAnchor: 'end' },
      { x: position.x, y: position.y - 15, textAnchor: 'middle' },
      { x: position.x, y: position.y + 24, textAnchor: 'middle' },
      { x: position.x + 12, y: position.y - 10, textAnchor: 'start' },
      { x: position.x - 12, y: position.y - 10, textAnchor: 'end' },
      { x: position.x + 12, y: position.y + 18, textAnchor: 'start' },
      { x: position.x - 12, y: position.y + 18, textAnchor: 'end' },
    ];

    let chosen: MapLabelPlacement | null = null;
    let chosenBox: LabelBox | null = null;

    for (const candidate of candidates) {
      const left =
        candidate.textAnchor === 'start'
          ? candidate.x
          : candidate.textAnchor === 'end'
          ? candidate.x - width
          : candidate.x - width / 2;
      const box: LabelBox = { x: left, y: candidate.y - 10, width, height };
      if (
        box.x < 3 ||
        box.y < 3 ||
        box.x + box.width > MAP_WIDTH - 3 ||
        box.y + box.height > MAP_HEIGHT - 3
      ) {
        continue;
      }
      if (occupied.some((item) => boxesOverlap(box, item.box, item.kind === 'label' ? 2 : 0))) {
        continue;
      }
      chosen = candidate;
      chosenBox = box;
      break;
    }

    if (!chosen || !chosenBox) {
      const baselineY = Math.min(MAP_HEIGHT - 5, Math.max(13, position.y + 4));
      const left = Math.max(3, Math.min(position.x + 12, MAP_WIDTH - width - 3));
      chosen = { x: left, y: baselineY, textAnchor: 'start' };
      chosenBox = { x: left, y: baselineY - 10, width, height };
    }

    placements.set(member.device_id, chosen);
    occupied.push({ box: chosenBox, kind: 'label' });
  }

  return placements;
}

function edgeStroke(kind: EdgeKind, isDark: boolean): string {
  if (kind === 'direct') return isDark ? '#34d399' : '#059669';
  if (kind === 'anchor') return isDark ? '#38bdf8' : '#0284c7';
  return isDark ? '#fbbf24' : '#d97706';
}

const WorldMapBackdrop = React.memo(function WorldMapBackdrop() {
  const landPath = getWorldLandPath();
  const satelliteUrl = getBlueMarbleTextureUrl();

  return (
    <g aria-hidden="true">
      <defs>
        <linearGradient id="topo-map-ocean" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="#071827" />
          <stop offset="52%" stopColor="#0a2135" />
          <stop offset="100%" stopColor="#06131f" />
        </linearGradient>
        <linearGradient id="topo-map-wash" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="#030b14" stopOpacity="0.18" />
          <stop offset="52%" stopColor="#061625" stopOpacity="0.30" />
          <stop offset="100%" stopColor="#020810" stopOpacity="0.62" />
        </linearGradient>
        <radialGradient id="topo-map-vignette" cx="50%" cy="48%" r="72%">
          <stop offset="58%" stopColor="#020810" stopOpacity="0" />
          <stop offset="100%" stopColor="#01050b" stopOpacity="0.64" />
        </radialGradient>
        <pattern id="topo-map-scanlines" width="4" height="4" patternUnits="userSpaceOnUse">
          <rect width="4" height="1" fill="#7dd3fc" opacity="0.045" />
        </pattern>
      </defs>

      <rect width={MAP_WIDTH} height={MAP_HEIGHT} fill="url(#topo-map-ocean)" />
      <image
        href={satelliteUrl}
        x={0}
        y={0}
        width={MAP_WIDTH}
        height={MAP_HEIGHT}
        preserveAspectRatio="none"
        opacity={0.38}
        style={{ filter: 'saturate(0.62) brightness(0.68) contrast(1.08)' }}
      />
      <rect width={MAP_WIDTH} height={MAP_HEIGHT} fill="url(#topo-map-wash)" />

      <g fill="none" stroke="rgba(125, 211, 252, 0.13)" strokeWidth={0.75} vectorEffect="non-scaling-stroke">
        {GRATICULE_LONGITUDES.map((lng) => {
          const x = projectMapX(lng);
          return <line key={`lng-${lng}`} x1={x} y1={0} x2={x} y2={MAP_HEIGHT} />;
        })}
        {GRATICULE_LATITUDES.map((lat) => {
          const y = projectMapY(lat);
          return <line key={`lat-${lat}`} x1={0} y1={y} x2={MAP_WIDTH} y2={y} />;
        })}
      </g>
      <g fill="none" stroke="rgba(125, 211, 252, 0.27)" strokeWidth={0.9} strokeDasharray="4 5" vectorEffect="non-scaling-stroke">
        <line x1={MAP_WIDTH / 2} y1={0} x2={MAP_WIDTH / 2} y2={MAP_HEIGHT} />
        <line x1={0} y1={MAP_HEIGHT / 2} x2={MAP_WIDTH} y2={MAP_HEIGHT / 2} />
      </g>

      <path
        d={landPath}
        fill="#0b2435"
        fillOpacity={0.68}
        fillRule="evenodd"
        stroke="#659fba"
        strokeOpacity={0.58}
        strokeWidth={0.65}
        strokeLinejoin="round"
      />
      <path
        d={landPath}
        fill="none"
        stroke="#38bdf8"
        strokeOpacity={0.10}
        strokeWidth={2.4}
        strokeLinejoin="round"
      />

      <rect width={MAP_WIDTH} height={MAP_HEIGHT} fill="url(#topo-map-scanlines)" />
      <rect width={MAP_WIDTH} height={MAP_HEIGHT} fill="url(#topo-map-vignette)" />
      <rect
        x={0.5}
        y={0.5}
        width={MAP_WIDTH - 1}
        height={MAP_HEIGHT - 1}
        fill="none"
        stroke="rgba(125, 211, 252, 0.32)"
        vectorEffect="non-scaling-stroke"
      />
    </g>
  );
});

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
  const [viewMode, setViewMode] = useState<ViewMode>('map');
  const isMap = viewMode === 'map';

  const visibleMembers = useMemo(() => {
    const teamFilter = selectedTeamId ?? 'all';
    if (teamFilter === 'all') return members;
    if (teamFilter === '__unassigned__') return members.filter((member) => !member.team_id);
    return members.filter((member) => member.team_id === teamFilter);
  }, [members, selectedTeamId]);

  const locatedMembers = useMemo(
    () => visibleMembers.filter(hasReportedLocation),
    [visibleMembers]
  );
  const unlocatedCount = visibleMembers.length - locatedMembers.length;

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

  const graphPositions = useMemo(() => computeNodePositions(visibleMembers), [visibleMembers]);
  const mapPositions = useMemo(() => {
    const next = new Map<string, MapNodePosition>();
    for (const member of locatedMembers) {
      next.set(member.device_id, projectMapPoint(member.geo_lng, member.geo_lat));
    }
    return next;
  }, [locatedMembers]);
  const mapLabelPlacements = useMemo(
    () => computeMapLabelPlacements(locatedMembers, mapPositions),
    [locatedMembers, mapPositions]
  );

  const selectedMember = selectedDeviceId
    ? members.find((member) => member.device_id === selectedDeviceId) ?? null
    : null;

  const textPrimary = resolvedDark ? 'text-slate-100' : 'text-slate-900';
  const textMuted = resolvedDark ? 'text-slate-400' : 'text-slate-600';
  const panelBorder = resolvedDark ? 'border-white/[0.10]' : 'border-slate-200/90';
  const labelFill = isMap ? '#e2e8f0' : resolvedDark ? '#e2e8f0' : '#0f172a';
  const labelHalo = isMap ? '#040b14' : resolvedDark ? '#060B16' : '#E6EFF8';
  const selectionStroke = isMap || resolvedDark ? '#38bdf8' : '#0284c7';
  const nodeHalo = isMap ? '#040b14' : resolvedDark ? '#060B16' : '#E6EFF8';
  const gridColor = resolvedDark ? 'rgba(148, 163, 184, 0.20)' : 'rgba(71, 85, 105, 0.16)';
  const edgeIsDark = isMap || resolvedDark;
  const renderedMembers = isMap ? locatedMembers : visibleMembers;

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
        <div className="flex flex-wrap items-center gap-2">
          <div className={`flex items-center gap-2 text-xs font-semibold ${textPrimary}`}>
            <Layers className="w-4 h-4 text-sky-500" />
            <span>{t('dash.topology')}</span>
          </div>
          <div
            role="group"
            aria-label={`${t('topo.viewMap')} / ${t('topo.viewGraph')}`}
            className={`inline-flex items-center rounded-md border p-0.5 ${
              resolvedDark
                ? 'border-white/10 bg-slate-900/70'
                : 'border-slate-200 bg-white/80'
            }`}
          >
            <button
              type="button"
              data-testid="topo-view-map"
              aria-pressed={isMap}
              onClick={() => setViewMode('map')}
              className={`inline-flex items-center gap-1 rounded px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer ${
                isMap
                  ? resolvedDark
                    ? 'bg-sky-500/20 text-sky-200 ring-1 ring-inset ring-sky-400/35'
                    : 'bg-sky-700 text-white shadow-sm'
                  : resolvedDark
                  ? 'text-slate-400 hover:text-slate-100'
                  : 'text-slate-600 hover:text-slate-900'
              }`}
            >
              <MapIcon className="w-3 h-3" />
              <span>{t('topo.viewMap')}</span>
            </button>
            <button
              type="button"
              data-testid="topo-view-graph"
              aria-pressed={!isMap}
              onClick={() => setViewMode('graph')}
              className={`inline-flex items-center gap-1 rounded px-2 py-0.5 text-[11px] font-medium transition-colors cursor-pointer ${
                !isMap
                  ? resolvedDark
                    ? 'bg-sky-500/20 text-sky-200 ring-1 ring-inset ring-sky-400/35'
                    : 'bg-sky-700 text-white shadow-sm'
                  : resolvedDark
                  ? 'text-slate-400 hover:text-slate-100'
                  : 'text-slate-600 hover:text-slate-900'
              }`}
            >
              <Network className="w-3 h-3" />
              <span>{t('topo.viewGraph')}</span>
            </button>
          </div>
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
          {unlocatedCount > 0 && (
            <span
              data-testid="topo-unlocated-count"
              className={`inline-flex items-center gap-1 ${
                resolvedDark ? 'text-amber-300/90' : 'text-amber-700'
              }`}
            >
              <i className="size-2 border border-dashed border-current rounded-full" />
              {t('topo.unlocatedDevices', { count: unlocatedCount })}
            </span>
          )}
        </div>
      </div>

      <div
        className={`relative z-10 flex-1 min-h-[420px] overflow-hidden ${
          isMap ? 'bg-[#040b14]' : ''
        }`}
      >
        {!isMap && (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-0 opacity-30"
            style={{
              backgroundImage: `radial-gradient(${gridColor} 1px, transparent 1px)`,
              backgroundSize: '26px 26px',
            }}
          />
        )}

        <svg
          role="group"
          aria-label={t('dash.topology')}
          data-testid={isMap ? 'topo-2d-map' : 'topo-2d-graph'}
          viewBox={isMap ? `0 0 ${MAP_WIDTH} ${MAP_HEIGHT}` : `0 0 ${VIEW_WIDTH} ${VIEW_HEIGHT}`}
          preserveAspectRatio="xMidYMid meet"
          className="relative h-full w-full min-h-[420px]"
        >
          {isMap && <WorldMapBackdrop />}

          {edges.map((edge) => {
            const mapSource = isMap ? mapPositions.get(edge.sourceId) : undefined;
            const mapTarget = isMap ? mapPositions.get(edge.targetId) : undefined;
            const source = isMap ? mapSource : graphPositions.get(edge.sourceId);
            const target = isMap ? mapTarget : graphPositions.get(edge.targetId);
            if (!source || !target) return null;

            const isActive = Boolean(
              activeCommEvent &&
                ((activeCommEvent.fromId === edge.sourceId &&
                  activeCommEvent.toId === edge.targetId) ||
                  (activeCommEvent.fromId === edge.targetId &&
                    activeCommEvent.toId === edge.sourceId))
            );
            const color = edgeStroke(edge.kind, edgeIsDark);
            const sourceMember = visibleById.get(edge.sourceId);
            const targetMember = visibleById.get(edge.targetId);
            const pathData =
              isMap && mapSource && mapTarget
                ? greatCirclePath(mapSource, mapTarget)
                : `M${source.x.toFixed(1)} ${source.y.toFixed(1)}L${target.x.toFixed(1)} ${target.y.toFixed(1)}`;

            return (
              <g key={edge.id}>
                <title>
                  {sourceMember && targetMember
                    ? `${memberDisplayName(sourceMember)} ↔ ${memberDisplayName(targetMember)}`
                    : edge.id}
                </title>
                {isActive && (
                  <path
                    d={pathData}
                    fill="none"
                    stroke={color}
                    strokeWidth={isMap ? 6 : 7}
                    strokeLinecap="round"
                    strokeLinejoin="round"
                    opacity={0.18}
                  />
                )}
                <path
                  d={pathData}
                  fill="none"
                  stroke={color}
                  strokeWidth={isActive ? (isMap ? 2.4 : 2.8) : isMap ? 1.5 : 1.8}
                  strokeLinecap="round"
                  strokeLinejoin="round"
                  strokeDasharray={edge.kind === 'cached' ? '6 6' : undefined}
                  opacity={edge.kind === 'cached' ? 0.65 : isActive ? 1 : 0.72}
                />
              </g>
            );
          })}

          {renderedMembers.map((member) => {
            const position = isMap
              ? mapPositions.get(member.device_id)
              : graphPositions.get(member.device_id);
            if (!position) return null;

            const isSelected = selectedDeviceId === member.device_id;
            const isZoneSelected = selectedZoneId === member.zone_id && !selectedDeviceId;
            const fill = member.online
              ? edgeIsDark
                ? '#10b981'
                : '#059669'
              : edgeIsDark
              ? '#64748b'
              : '#94a3b8';
            const displayName = memberDisplayName(member);
            const graphLabel: MapLabelPlacement = {
              x: position.x,
              y: position.y + 26,
              textAnchor: 'middle',
            };
            const label = isMap
              ? mapLabelPlacements.get(member.device_id) ?? {
                  x: position.x + 12,
                  y: position.y + 4,
                  textAnchor: 'start' as const,
                }
              : graphLabel;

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

                {isMap && member.online && (
                  member.is_anchor ? (
                    <rect
                      x={position.x - 13}
                      y={position.y - 13}
                      width={26}
                      height={26}
                      rx={4}
                      fill={fill}
                      opacity={0.14}
                    />
                  ) : (
                    <circle cx={position.x} cy={position.y} r={13} fill={fill} opacity={0.14} />
                  )
                )}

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
                  x={label.x}
                  y={label.y}
                  textAnchor={label.textAnchor}
                  fontSize={isMap ? 11 : 12}
                  fontWeight={isSelected || isZoneSelected ? 700 : 500}
                  fill={labelFill}
                  stroke={labelHalo}
                  strokeWidth={isMap ? 3.2 : 3}
                  style={{ paintOrder: 'stroke' }}
                  className="pointer-events-none select-none font-mono"
                >
                  {clipLabel(displayName, isMap ? 18 : 15)}
                </text>
              </g>
            );
          })}
        </svg>

        {visibleMembers.length === 0 && (
          <div
            className={`pointer-events-none absolute inset-0 flex items-center justify-center text-xs ${
              isMap ? 'text-slate-300' : textMuted
            }`}
          >
            {t('lite.empty')}
          </div>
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

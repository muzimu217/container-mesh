import React, { useEffect, useState, useCallback, useRef } from 'react';
import {
  MeshApiResponse,
  TransportMode,
} from './data/meshSnapshots';
import {
  fetchLiveRoster,
  panelToken,
  savePanelToken,
  LIVE_POLL_MS,
} from './data/liveMesh';
import { IsometricMeshCockpit } from './components/IsometricMeshCockpit';
import { NestedHierarchyInspector } from './components/NestedHierarchyInspector';
import {
  MinimalistProbeDashboard,
  ColorSchemePreference,
} from './components/MinimalistProbeDashboard';
import { DesignSystemManual } from './components/DesignSystemManual';

/**
 * The roster before the first answer arrives.
 *
 * Deliberately EMPTY rather than a demo network: the prototype's mock
 * scenarios showed a plausible-looking mesh for a moment before the real
 * data loaded, and a dashboard that can paint fiction is a dashboard that
 * lies.
 */
const EMPTY_ROSTER: MeshApiResponse = {
  account_id: '',
  network_name: '',
  roster_version: 0,
  generated_at: '',
  discovery_status: 'connected',
  is_cached: false,
  last_sync_at: '',
  retry_in_seconds: null,
  zones: [],
  members: [],
};
import {
  AlertTriangle,
  RefreshCw,
  CheckCircle2,
  Sun,
  Moon,
  Monitor,
  Menu,
  Info,
  KeyRound,
  X,
} from 'lucide-react';

/**
 * The skeleton painted in place of the data workspaces while no panel key
 * has been accepted yet.
 *
 * The shell (top bar, nav, status strip) renders around it unconditionally —
 * the key lives in a slim strip inside the header, never a fullscreen
 * overlay, and every slot here says plainly that data loads after the key
 * is entered, instead of printing zeros that were never measured.
 */
function PanelKeySkeleton({ isDark }: { isDark: boolean }) {
  const cardClass = isDark
    ? 'bg-slate-900/60 border border-white/[0.08]'
    : 'bg-white/80 border border-slate-200/80';
  const textMuted = isDark ? 'text-slate-400' : 'text-slate-500';
  const textTitle = isDark ? 'text-slate-100' : 'text-slate-900';
  const pulseBlock = isDark ? 'bg-slate-700/60' : 'bg-slate-200';
  // Same four slots as the live dashboard's bento hero row, so the page
  // keeps its shape when the real cards take over.
  const slots = [
    '在线节点 / 名册总数',
    '全网实时上下行速率',
    '累计总流量 & 通道结构',
    '自托管信任锚点',
  ];
  return (
    <div className="space-y-4" aria-live="polite">
      <div className={`p-4 rounded-xl ${cardClass}`}>
        <div
          className={`text-[11px] font-mono tracking-[0.12em] mb-1.5 ${
            isDark ? 'text-sky-400' : 'text-sky-700'
          }`}
        >
          CMESH · PANEL
        </div>
        <div className={`text-base font-bold ${textTitle}`}>看板未连接</div>
        <p className={`text-xs ${textMuted} leading-relaxed mt-1`}>
          输入顶栏的看板钥匙后载入数据。钥匙在启动发现节点的终端里打印（
          <span className="font-mono">panel token</span>
          ），只用于读取本网络的状态，请勿外传。
        </p>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3.5">
        {slots.map((label) => (
          <div key={label} className={`p-4 rounded-xl ${cardClass}`}>
            <div className={`text-xs ${textMuted}`}>{label}</div>
            <div className={`mt-3 h-7 w-20 rounded ${pulseBlock} animate-pulse`} />
            <div className={`mt-3 text-[11px] font-mono ${textMuted}`}>
              输入看板钥匙后载入数据
            </div>
          </div>
        ))}
      </div>
      <div className={`p-6 rounded-xl border text-center text-xs font-mono ${cardClass} ${textMuted}`}>
        设备名册待载入 — 输入看板钥匙后显示分区与成员
      </div>
    </div>
  );
}

export default function App() {
  const [activeWorkspace, setActiveWorkspace] = useState<
    'standard' | 'cockpit' | 'spec' | 'boundary'
  >('standard');  // The roster starts EMPTY: the cockpit shows the real devices as soon as
  // the first answer arrives, and never paints the prototype's demo
  // numbers in the meantime.
  const [meshData, setMeshData] = useState<MeshApiResponse>(EMPTY_ROSTER);
  // Seeded from storage: whether this browser holds a 看板钥匙 at all. The
  // 401 flag alone is not enough to drive the UI — a connection-refused
  // poll never sets needsToken, and the strip would flap away while no
  // data can load either way.
  const [hasPanelKey, setHasPanelKey] = useState<boolean>(() => panelToken() !== '');
  const [needsToken, setNeedsToken] = useState<boolean>(() => panelToken() === '');
  const [liveError, setLiveError] = useState<string | null>(null);
  const [tokenInput, setTokenInput] = useState<string>('');
  const meshDataRef = useRef<MeshApiResponse>(EMPTY_ROSTER);
  useEffect(() => {
    meshDataRef.current = meshData;
  }, [meshData]);
  const [selectedZoneId, setSelectedZoneId] = useState<string | null>(null);
  const [selectedDeviceId, setSelectedDeviceId] = useState<string | null>(null);
  // 用户组 (team) filter, shared by the standard dashboard and the 3D
  // cockpit. Session-persistent: the choice lives in sessionStorage and
  // survives a re-mount within this tab.
  const [selectedTeamId, setSelectedTeamId] = useState<string | null>(() => {
    try {
      return window.sessionStorage.getItem('cmesh.teamfilter');
    } catch {
      return null;
    }
  });
  const [isFetchingApi, setIsFetchingApi] = useState<boolean>(false);
  const [retryCountdown, setRetryCountdown] = useState<number>(8);
  const [showFutureMultiMeshModal, setShowFutureMultiMeshModal] = useState<boolean>(false);
  const [showMobileNavMenu, setShowMobileNavMenu] = useState<boolean>(false);
  const [activeCommEvent, setActiveCommEvent] = useState<{
    fromId: string;
    toId: string;
    label: string;
  } | null>(null);

  // Unified Glassmorphism Appearance Mode: 'light' | 'dark' | 'system'
  const [colorSchemePref, setColorSchemePref] = useState<ColorSchemePreference>('dark');
  // Global cmesh-orb Fluid Stream Animation Intensity (0% to 100%, default 75%)
  const [ambientIntensity, setAmbientIntensity] = useState<number>(75);
  const [systemPrefersDark, setSystemPrefersDark] = useState<boolean>(() => {
    if (typeof window !== 'undefined' && window.matchMedia) {
      return window.matchMedia('(prefers-color-scheme: dark)').matches;
    }
    return false;
  });

  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const handler = (e: MediaQueryListEvent) => setSystemPrefersDark(e.matches);
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, []);

  const resolvedDark =
    colorSchemePref === 'system' ? systemPrefersDark : colorSchemePref === 'dark';

  // Apply unified dark/light glass shell across both standard dashboard & 3D cockpit
  const isGlassDarkShell =
    (activeWorkspace === 'standard' || activeWorkspace === 'cockpit') && resolvedDark;

  // Live roster. The prototype fetched a mock endpoint and fell back to
  // canned scenarios; the product has one source of truth — the discovery
  // node — and a failed fetch keeps the last good roster behind the
  // "node unreachable" banner instead of painting demo data.
  const fetchMeshFromBackend = useCallback(async () => {
    setIsFetchingApi(true);
    const previous = meshDataRef.current;
    const { data, needsToken, error } = await fetchLiveRoster(previous);
    setMeshData(data);
    setNeedsToken(needsToken);
    setLiveError(error);
    if (data.retry_in_seconds) {
      setRetryCountdown(data.retry_in_seconds);
    }
    setIsFetchingApi(false);
  }, []);

  useEffect(() => {
    fetchMeshFromBackend();
    const timer = window.setInterval(() => {
      fetchMeshFromBackend();
    }, LIVE_POLL_MS);
    return () => window.clearInterval(timer);
  }, [fetchMeshFromBackend]);

  // Store the 看板钥匙 from the header strip and immediately retry the
  // roster. On success the strip removes itself (needsToken false, key
  // present); on rejection the strip stays and shows why.
  const submitPanelKey = useCallback(() => {
    const key = tokenInput.trim();
    savePanelToken(key);
    setHasPanelKey(key !== '');
    fetchMeshFromBackend();
  }, [tokenInput, fetchMeshFromBackend]);

  // Automatic retry countdown when the discovery node is unreachable.
  useEffect(() => {
    if (!meshData || meshData.discovery_status !== 'disconnected_cached') return;
    const timer = window.setInterval(() => {
      setRetryCountdown((prev) => (prev <= 1 ? Math.round(LIVE_POLL_MS / 1000) : prev - 1));
    }, 1000);
    return () => clearInterval(timer);
  }, [meshData.discovery_status]);

  const handleTriggerCommEvent = (fromId: string, toId: string, label: string) => {
    setActiveCommEvent({ fromId, toId, label });
    window.setTimeout(() => {
      setActiveCommEvent((current) => (current?.label === label ? null : current));
    }, 4500);
  };

  const onlineCount = meshData.members.filter((m) => m.online).length;
  const totalCount = meshData.members.length;
  // The header strip asks for the key whenever this browser has none, the
  // node refused the one it has, or nothing ever loaded and the last fetch
  // failed (so the page can say why it is empty). Once a roster is on
  // screen, ordinary errors fall back to the cached banner instead.
  const showKeyStrip =
    !hasPanelKey || needsToken || (liveError !== null && totalCount === 0);
  // True only when the strip condition holds AND no roster ever arrived.
  // With a last-good roster in hand (key revoked mid-session) the
  // dashboards stay visible behind the cached banner instead of being
  // swapped for the skeleton — the strip carries the "needs key" message.
  const panelLocked = showKeyStrip && totalCount === 0;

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
      className={`min-h-screen flex flex-col transition-colors duration-500 relative overflow-x-hidden ${
        isGlassDarkShell
          ? 'bg-[#050912] text-slate-100'
          : 'bg-[#EEF4FA] text-slate-900'
      }`}
    >
      {/* Global Page-Level Fluid Stream & cmesh-orb Backdrop */}
      <div
        aria-hidden="true"
        className="pointer-events-none fixed inset-0 overflow-hidden z-0"
      >
        <div
          className={`absolute inset-0 transition-opacity duration-500 ${
            isGlassDarkShell ? 'cmesh-fluid-gradient-dark' : 'cmesh-fluid-gradient-light'
          }`}
          style={{
            opacity: Math.max(0.2, normalizedIntensity * 0.85),
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />
        <div
          className={`cmesh-orb cmesh-orb-a -top-36 -left-28 w-[520px] h-[520px] blur-3xl ${
            isGlassDarkShell ? 'bg-sky-500/20' : 'bg-sky-400/28'
          }`}
          style={{
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />
        <div
          className={`cmesh-orb cmesh-orb-b top-1/3 -right-32 w-[480px] h-[480px] blur-3xl ${
            isGlassDarkShell ? 'bg-emerald-500/15' : 'bg-teal-300/25'
          }`}
          style={{
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />
        <div
          className={`cmesh-orb cmesh-orb-c -bottom-36 left-1/3 w-[540px] h-[540px] blur-3xl ${
            isGlassDarkShell ? 'bg-indigo-500/18' : 'bg-indigo-300/24'
          }`}
          style={{
            animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
          }}
        />
      </div>

      {/* ================= 1. TOP BAR: slim single-line header ================= */}
      <header
        className={`sticky top-0 z-30 border-b transition-colors duration-300 backdrop-blur-xl ${
          isGlassDarkShell
            ? 'bg-slate-950/75 border-white/[0.10] text-slate-100'
            : 'bg-white/80 border-white/90 shadow-2xs text-slate-900'
        }`}
      >
        <div className="px-3 sm:px-6 py-2 flex items-center justify-between gap-2">
        {/* Zone 1: Brand */}
        <a
          href="#top"
          onClick={(e) => {
            e.preventDefault();
            setActiveWorkspace('standard');
            setSelectedZoneId(null);
            setSelectedDeviceId(null);
          }}
          className={`text-base font-bold tracking-tight font-mono whitespace-nowrap shrink-0 ${
            isGlassDarkShell ? 'text-white' : 'text-slate-900'
          }`}
        >
          cmesh
        </a>

        {/* Zone 2: Navigation — collapses into a dropdown below 768px */}
        <nav
          className={`hidden sm:flex items-center gap-6 text-xs font-medium ${
            isGlassDarkShell ? 'text-slate-400' : 'text-slate-600'
          }`}
        >
          {[
            { key: 'standard' as const, label: '探针台' },
            { key: 'cockpit' as const, label: '3D 驾驶舱' },
          ].map((item) => (
            <button
              key={item.key}
              onClick={() => setActiveWorkspace(item.key)}
              className={`py-1 border-b-2 transition-colors whitespace-nowrap shrink-0 cursor-pointer ${
                activeWorkspace === item.key
                  ? isGlassDarkShell
                    ? 'border-sky-400 text-white font-semibold'
                    : 'border-sky-600 text-slate-900 font-semibold'
                  : isGlassDarkShell
                  ? 'border-transparent hover:text-white'
                  : 'border-transparent hover:text-slate-900'
              }`}
            >
              {item.label}
            </button>
          ))}
        </nav>

        {/* Mobile-only overflow menu (primary nav) */}
        <div className="sm:hidden relative">
          <button
            onClick={() => setShowMobileNavMenu(!showMobileNavMenu)}
            aria-label="打开导航菜单"
            className={`p-1.5 rounded-lg border cursor-pointer ${
              isGlassDarkShell
                ? 'bg-slate-900/80 border-white/10 text-slate-300'
                : 'bg-slate-100/90 border-slate-200/80 text-slate-600'
            }`}
          >
            <Menu className="w-4 h-4" />
          </button>
          {showMobileNavMenu && (
            <div
              className={`absolute right-0 top-full mt-2 w-40 rounded-xl border shadow-xl z-50 overflow-hidden ${
                isGlassDarkShell
                  ? 'bg-slate-900 border-white/10 text-slate-200'
                  : 'bg-white border-slate-200 text-slate-900'
              }`}
            >
              <button
                onClick={() => {
                  setActiveWorkspace('standard');
                  setShowMobileNavMenu(false);
                }}
                className="block w-full text-left px-3 py-2 text-xs cursor-pointer hover:bg-sky-500/10"
              >
                探针台
              </button>
              <button
                onClick={() => {
                  setActiveWorkspace('cockpit');
                  setShowMobileNavMenu(false);
                }}
                className="block w-full text-left px-3 py-2 text-xs cursor-pointer hover:bg-sky-500/10"
              >
                3D 驾驶舱
              </button>
              {/* Secondary controls parked in the mobile drawer */}
              <div
                className={`px-3 py-2 border-t space-y-2 ${
                  isGlassDarkShell ? 'border-white/10' : 'border-slate-200'
                }`}
              >
                <div className="text-[11px] font-mono opacity-75">流光强度</div>
                <input
                  type="range"
                  min={0}
                  max={100}
                  step={5}
                  value={ambientIntensity}
                  onChange={(e) => setAmbientIntensity(parseInt(e.target.value, 10))}
                  className="w-full accent-sky-500 cursor-pointer"
                />
              </div>
            </div>
          )}
        </div>

        {/* Zone 3: Icon-only theme switch (single control, right side) */}
        <div className="flex items-center gap-2 shrink-0">
          {/* Fluid intensity: settings/gear-adjacent popover, desktop only (out of top bar on mobile — lives in the mobile menu) */}
          <div
            className={`hidden md:flex items-center gap-1.5 px-2.5 py-1 rounded-lg border text-xs ${
              isGlassDarkShell
                ? 'bg-slate-900/80 border-white/10 text-slate-300'
                : 'bg-slate-100/90 border-slate-200/80 text-slate-600'
            }`}
            title="调整流光背景动画强度"
          >
            <input
              type="range"
              min={0}
              max={100}
              step={5}
              value={ambientIntensity}
              onChange={(e) => setAmbientIntensity(parseInt(e.target.value, 10))}
              className="w-16 accent-sky-500 cursor-pointer"
              aria-label="流光强度"
            />
            <span className="font-mono text-[11px] tabular-nums w-8 text-right">
              {ambientIntensity}%
            </span>
          </div>

          {/* Icon-only theme cycler: 亮色 → 暗黑 → 自动 (single control, no duplicate) */}
          <button
            onClick={() =>
              setColorSchemePref(
                colorSchemePref === 'light' ? 'dark' : colorSchemePref === 'dark' ? 'system' : 'light'
              )
            }
            title={
              colorSchemePref === 'light'
                ? '主题：亮色（点击切换到暗黑）'
                : colorSchemePref === 'dark'
                ? '主题：暗黑（点击切换到自动跟随系统）'
                : '主题：自动跟随系统（点击切换到亮色）'
            }
            aria-label="切换主题"
            className={`p-1.5 rounded-lg border cursor-pointer ${
              isGlassDarkShell
                ? 'bg-slate-900/80 border-white/10 text-slate-300'
                : 'bg-slate-100/90 border-slate-200/80 text-slate-600'
            }`}
          >
            {colorSchemePref === 'light' ? (
              <Sun className="w-4 h-4 text-amber-500" />
            ) : colorSchemePref === 'dark' ? (
              <Moon className="w-4 h-4 text-sky-400" />
            ) : (
              <Monitor className="w-4 h-4" />
            )}
          </button>

          {/* Sync: icon button with accessible title */}
          <button
            onClick={() => fetchMeshFromBackend()}
            title="同步 /api/mesh"
            aria-label="同步 /api/mesh"
            className={`p-1.5 rounded-lg transition-colors cursor-pointer shrink-0 ${
              isGlassDarkShell
                ? 'bg-sky-600 hover:bg-sky-500 text-white'
                : 'bg-slate-900 hover:bg-slate-800 text-white'
            }`}
          >
            <RefreshCw className={`w-4 h-4 ${isFetchingApi ? 'animate-spin' : ''}`} />
          </button>
        </div>
        </div>

        {/* Key strip: a slim, non-blocking row INSIDE the top bar. The page
            below stays fully interactive; data loads once the key is
            accepted and the strip disappears on its own. It deliberately
            names the two different secrets: the 看板钥匙 (X-Panel-Token)
            only reads this dashboard, and joining the network is a separate
            加群邀请码 that never appears here. */}
        {showKeyStrip && (
          <div
            className={`px-3 sm:px-6 py-2 border-t flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs ${
              isGlassDarkShell
                ? 'border-white/[0.08] bg-amber-400/[0.06]'
                : 'border-slate-200/70 bg-amber-50/70'
            }`}
          >
            <KeyRound className="w-3.5 h-3.5 shrink-0 text-sky-500" />
            <span className={isGlassDarkShell ? 'text-slate-300' : 'text-slate-600'}>
              输入看板钥匙后载入数据 — 钥匙在启动发现节点的终端里打印（
              <span className="font-mono">panel token</span>
              ），只用于读取本网络状态，请勿外传
            </span>
            {liveError && (
              <span
                className={`${
                  isGlassDarkShell ? 'text-amber-300' : 'text-amber-700'
                } font-medium`}
              >
                {liveError}
              </span>
            )}
            <div className="flex items-center gap-2 ml-auto">
              <input
                type="password"
                autoComplete="off"
                value={tokenInput}
                onChange={(e) => setTokenInput(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    submitPanelKey();
                  }
                }}
                placeholder="粘贴看板钥匙"
                className="w-52 sm:w-64 min-w-0 rounded-lg border border-slate-300 dark:border-white/15 bg-slate-50 dark:bg-slate-950 px-2.5 py-1.5 font-mono text-xs text-slate-900 dark:text-slate-100"
              />
              <button
                onClick={submitPanelKey}
                className="rounded-lg bg-sky-600 hover:bg-sky-700 text-white text-xs font-semibold px-3.5 py-1.5 cursor-pointer whitespace-nowrap"
              >
                载入数据
              </button>
            </div>
          </div>
        )}
      </header>

      {/* ================= 2. SLIM STATUS STRIP (single row; duplicate mode switcher removed) ================= */}
      <section
        className={`border-b px-3 sm:px-6 py-2 transition-colors duration-300 backdrop-blur-lg ${
          isGlassDarkShell
            ? 'bg-slate-900/55 border-white/[0.08] text-slate-200'
            : 'bg-white/75 border-white/80 text-slate-900'
        }`}
      >
        <div className="max-w-[1440px] mx-auto flex items-center justify-between gap-3 min-w-0">
          <div className="flex items-center gap-3 min-w-0 text-xs font-mono">
            <span
              className={`truncate ${
                isGlassDarkShell ? 'text-slate-100' : 'text-slate-900'
              }`}
            >
              {panelLocked ? '看板未连接' : meshData.network_name || '—'}
            </span>
            <span
              aria-hidden="true"
              className={isGlassDarkShell ? 'text-slate-600' : 'text-slate-300'}
            >
              ·
            </span>
            <span
              className={`shrink-0 font-semibold ${
                panelLocked
                  ? isGlassDarkShell
                    ? 'text-slate-400'
                    : 'text-slate-500'
                  : meshData.is_cached
                  ? isGlassDarkShell
                    ? 'text-amber-400'
                    : 'text-amber-700'
                  : isGlassDarkShell
                  ? 'text-emerald-400'
                  : 'text-emerald-700'
              }`}
            >
              {panelLocked ? '○ 未连接' : meshData.is_cached ? '▲ 缓存' : '● 实时'}
            </span>
          </div>
          <div className="flex items-baseline gap-2 shrink-0">
            <span
              className={`text-sm font-bold font-mono tabular-nums ${
                isGlassDarkShell ? 'text-white' : 'text-slate-900'
              }`}
            >
              {panelLocked ? '— / —' : `${onlineCount} / ${totalCount}`}
            </span>
            <span
              className={`text-[11px] ${
                isGlassDarkShell ? 'text-slate-300' : 'text-slate-700'
              }`}
            >
              在线
            </span>
          </div>
        </div>
      </section>

      {/* ================= 3. DISCOVERY NODE LOST / CACHED SNAPSHOT WARNING BANNER ================= */}
      {/* Gated on members.length: a 401 with no roster ever loaded also
          produces is_cached=true, but "cached data" would be a lie when
          there is nothing cached — the key strip covers that case. */}
      {meshData.is_cached && meshData.members.length > 0 && (
        <div className="bg-amber-50 border-b border-amber-200 px-6 py-2.5 text-amber-950">
          <div className="max-w-[1440px] mx-auto flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs">
            <div className="flex items-center gap-2">
              <AlertTriangle className="w-4 h-4 text-amber-600 shrink-0" />
              <span>
                <strong>发现节点连接中断 · 当前显示的是缓存数据</strong>：保留最后一次有效名册快照（v
                {meshData.roster_version}，生成于 {meshData.generated_at.slice(11, 19)} UTC）。已建立的点对点直连不受影响，后台正在自动重连（
                <span className="font-mono font-bold">{retryCountdown}s</span> 后自动恢复，无需手动刷新页面）。
              </span>
            </div>
            <button
              onClick={() => fetchMeshFromBackend()}
              className="px-3 py-1 bg-amber-700 hover:bg-amber-800 text-white rounded font-medium shrink-0 cursor-pointer whitespace-nowrap"
            >
              立即重试连接
            </button>
          </div>
        </div>
      )}

      {/* ================= 4. MAIN WORKSPACE CONTENT ================= */}
      {/* The key strip lives in the header; the workspace below renders
          unconditionally. While no key has been accepted (and no roster ever
          arrived) the data workspaces are replaced by the skeleton with its
          honest per-slot copy — the page never locks. */}
      <main className="relative z-10 flex-1 max-w-[1440px] w-full mx-auto px-6 py-5">
        {/* MODE 1: STANDARD MINIMALIST PROBE DASHBOARD (UNIFIED GLASSMORPHISM) */}
        {activeWorkspace === 'standard' && panelLocked && (
          <PanelKeySkeleton isDark={isGlassDarkShell} />
        )}
        {activeWorkspace === 'standard' && !panelLocked && (
          <MinimalistProbeDashboard
            meshData={meshData}
            selectedTeamId={selectedTeamId}
            onSelectTeam={setSelectedTeamId}
            selectedZoneId={selectedZoneId}
            selectedDeviceId={selectedDeviceId}
            onSelectZone={(zId) => setSelectedZoneId(zId)}
            onSelectDevice={(dId) => setSelectedDeviceId(dId)}
            onSwitchTo3DCockpit={(zId, dId) => {
              if (zId !== undefined) setSelectedZoneId(zId);
              if (dId !== undefined) setSelectedDeviceId(dId);
              setActiveWorkspace('cockpit');
            }}
            colorSchemePref={colorSchemePref}
            resolvedDark={resolvedDark}
            onChangeColorSchemePref={setColorSchemePref}
            ambientIntensity={ambientIntensity}
            onChangeAmbientIntensity={setAmbientIntensity}
          />
        )}

        {/* MODE 2: 3D HOLOGRAPHIC EARTH & ISOMETRIC LAB COCKPIT */}
        {activeWorkspace === 'cockpit' && panelLocked && (
          <PanelKeySkeleton isDark={isGlassDarkShell} />
        )}
        {activeWorkspace === 'cockpit' && !panelLocked && (
          <div className="flex flex-col lg:flex-row items-stretch gap-5 min-h-[640px]">
            <div className="flex-1 flex flex-col min-w-0">
              <IsometricMeshCockpit
                zones={meshData.zones}
                members={meshData.members}
                selectedTeamId={selectedTeamId}
                isCached={meshData.is_cached}
                selectedZoneId={selectedZoneId}
                selectedDeviceId={selectedDeviceId}
                onSelectZone={(zId) => setSelectedZoneId(zId)}
                onSelectDevice={(dId) => setSelectedDeviceId(dId)}
                activeCommEvent={activeCommEvent}
                ambientIntensity={ambientIntensity}
                onChangeAmbientIntensity={setAmbientIntensity}
                resolvedDark={resolvedDark}
              />
            </div>

            <NestedHierarchyInspector
              meshData={meshData}
              selectedZoneId={selectedZoneId}
              selectedDeviceId={selectedDeviceId}
              onSelectZone={(zId) => setSelectedZoneId(zId)}
              onSelectDevice={(dId) => setSelectedDeviceId(dId)}
            />
          </div>
        )}

        {activeWorkspace === 'spec' && (
          <DesignSystemManual
            onApplyScenarioAndJump={() => {
              setActiveWorkspace('standard');
            }}
          />
        )}

        {activeWorkspace === 'boundary' && (
          <div className="space-y-6 pb-10">
            <div className="bg-white border border-slate-200 rounded-lg p-6 space-y-4 text-slate-900">
              <div className="flex items-center justify-between">
                <div>
                  <div className="text-xs font-mono text-sky-700 font-semibold">
                    REAL API CONTRACT & PRODUCT FACT BOUNDARIES
                  </div>
                  <h2 className="text-xl font-bold text-slate-900 mt-1">
                    真实 `/api/mesh` 接口实时响应与产品事实边界验证
                  </h2>
                </div>
                <div className="flex items-center gap-2">
                  <button
                    onClick={() => setActiveWorkspace('standard')}
                    className="px-3.5 py-1.5 bg-slate-100 hover:bg-slate-200 text-slate-800 text-xs font-medium rounded cursor-pointer"
                  >
                    返回普通模式看板
                  </button>
                  <button
                    onClick={() => setActiveWorkspace('cockpit')}
                    className="px-3.5 py-1.5 bg-slate-900 text-white text-xs font-medium rounded cursor-pointer"
                  >
                    进入 3D 驾驶舱
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
                <div className="space-y-2">
                  <div className="flex items-center justify-between text-xs font-mono text-slate-600">
                    <span>GET /api/mesh (实时名册)</span>
                    <span className="text-emerald-700 font-semibold">200 OK · application/json</span>
                  </div>
                  <pre className="p-4 bg-slate-900 text-slate-100 rounded-md text-xs font-mono overflow-x-auto max-h-[460px] leading-relaxed">
                    {JSON.stringify(
                      {
                        account_id: meshData.account_id,
                        network_name: meshData.network_name,
                        roster_version: meshData.roster_version,
                        generated_at: meshData.generated_at,
                        discovery_status: meshData.discovery_status,
                        is_cached: meshData.is_cached,
                        members: meshData.members.map((m) => ({
                          device_id: m.device_id,
                          display_name: m.display_name,
                          online: m.online,
                          endpoints: m.endpoints,
                          last_seen: m.last_seen,
                          is_anchor: m.is_anchor,
                          transport: m.transport,
                        })),
                      },
                      null,
                      2
                    )}
                  </pre>
                </div>

                <div className="space-y-4 text-xs text-slate-700">
                  <div className="p-4 bg-slate-50 border border-slate-200 rounded-md space-y-2">
                    <div className="font-bold text-slate-900 text-sm flex items-center gap-1.5">
                      <CheckCircle2 className="w-4 h-4 text-emerald-600" />
                      <span>第一部分：当前已完成的核心事实能力</span>
                    </div>
                    <p className="text-slate-600 leading-relaxed">
                      以下能力已在 `cmesh` 核心架构中验证完成，并在本客户端容器详情检视器中提供真实交互闭环：
                    </p>
                    <ul className="space-y-1 font-mono text-[11px] text-slate-800 pl-2">
                      <li>· 用户态私有组网（不要求 root、不要求 CAP_NET_ADMIN、不依赖 TUN）</li>
                      <li>· 自托管锚点与设备名册发现（account_id / roster_version / endpoints）</li>
                      <li>· 容器间点对点加密消息发送（Userspace Message Stream）</li>
                      <li>· 大文件分片流式传输与 SHA-256 校验</li>
                      <li>· 真实按需 RTT 往返延迟探测（不编造后台常驻虚假曲线）</li>
                      <li>· 白名单受控远程命令执行（仅允许授权白名单指令）</li>
                    </ul>
                  </div>

                  <div className="p-4 bg-amber-50/60 border border-amber-200 rounded-md space-y-2">
                    <div className="font-bold text-amber-950 text-sm flex items-center gap-1.5">
                      <Info className="w-4 h-4 text-amber-600" />
                      <span>第二部分：后续产品化扩展能力（界面仅做预留，绝不伪造）</span>
                    </div>
                    <ul className="space-y-1 text-amber-900 pl-2">
                      <li>· <strong>加群邀请码生命周期</strong>：一键入网、过期时间与吊销管理（已预留槽位）</li>
                      <li>· <strong>一机多网与多租网切换</strong>：单客户端同时挂载多个隔离网络（见顶栏预留入口）</li>
                      <li>· <strong>单文件零外部依赖内嵌分发</strong>：通过 Go `go:embed` 将前端编译进单一二进制可执行文件</li>
                    </ul>
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}
      </main>

      {/* ================= FUTURE MULTI-MESH EXTENSION PREVIEW MODAL ================= */}
      {showFutureMultiMeshModal && (
        <div className="fixed inset-0 z-50 bg-slate-900/40 flex items-center justify-center p-4">
          <div className="bg-white border border-slate-200 rounded-lg max-w-lg w-full p-5 shadow-lg space-y-4 text-slate-900">
            <div className="flex items-center justify-between border-b border-slate-200 pb-3">
              <div>
                <div className="text-[11px] font-mono text-sky-700 font-semibold">
                  FUTURE EXTENSION SLOT · MULTI-MESH & GROUP INVITE CODE
                </div>
                <h3 className="text-base font-bold text-slate-900 mt-0.5">
                  多租网切换（一机多网）与加群邀请码扩展预留说明
                </h3>
              </div>
              <button
                onClick={() => setShowFutureMultiMeshModal(false)}
                className="p-1 text-slate-400 hover:text-slate-700 cursor-pointer"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="space-y-3 text-xs text-slate-600 leading-relaxed">
              <p>
                根据产品设计边界规范（第十一章与第十五章），<strong>一机多网切换</strong>与<strong>加群邀请码自动入网</strong>属于后续产品化阶段能力，当前版本明确标注为预留扩展槽位，不伪装成已上线功能：
              </p>
              <div className="p-3 bg-slate-50 border border-slate-200 rounded font-mono space-y-1.5">
                <div className="text-slate-900 font-semibold">
                  ● 当前激活网络: 本机自组网 (Roster v{meshData.roster_version} · {meshData.members.length} 台设备)
                </div>
                <div className="text-slate-400">
                  ○ [未来预留槽位] 多网挂载（同一客户端同时挂载多张私有网）
                </div>
                <div className="text-slate-400">
                  ○ [未来预留槽位] 加群邀请码一键加入与吊销管理
                </div>
              </div>
            </div>

            <div className="flex justify-end pt-2">
              <button
                onClick={() => setShowFutureMultiMeshModal(false)}
                className="px-4 py-1.5 bg-slate-900 text-white text-xs font-medium rounded hover:bg-slate-800 cursor-pointer"
              >
                知悉并返回
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

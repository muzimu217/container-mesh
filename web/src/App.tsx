import React, {
  Suspense,
  lazy,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from 'react';
import {
  MeshApiResponse,
  TransportMode,
} from './data/meshSnapshots';
import {
  fetchLiveRoster,
  LIVE_POLL_MS,
} from './data/liveMesh';
import { type PanelLimit, scheduleAt } from './data/panelRequest';
import { RetryNotice } from './components/RetryNotice';
import {
  DEFAULT_NETWORK_NAME,
  isSessionEntry,
  KeyringEntry,
  loadKeyring,
  makeEntry,
  makeSessionEntry,
  persistKeyring,
} from './data/keyring';
import { OnboardingRoom, RoomKeyForm, RoomSwitcher, type RoomKeySubmit } from './components/KeyringUI';
import { LoginScreen } from './components/LoginScreen';
import { NestedHierarchyInspector } from './components/NestedHierarchyInspector';
import {
  MinimalistProbeDashboard,
  ColorSchemePreference,
} from './components/MinimalistProbeDashboard';
import {
  getCoordinateFlagsVersion,
  preloadCoordinateFlags,
  subscribeCoordinateFlags,
} from './data/flag';

const LazyIsometricMeshCockpit = lazy(() =>
  import('./components/IsometricMeshCockpit').then((module) => ({
    default: module.IsometricMeshCockpit,
  }))
);

const LazyDesignSystemManual = lazy(() =>
  import('./components/DesignSystemManual').then((module) => ({
    default: module.DesignSystemManual,
  }))
);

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
  Settings as SettingsIcon,
  X,
} from 'lucide-react';
import { useLang, type TKey } from './i18n';
import { SettingsPanel } from './components/SettingsPanel';
import { observeRtt, type RttHistory } from './data/rtt';
import { localizeRoster } from './i18n/roster';

/**
 * The skeleton painted in place of the data workspaces while no panel
 * credential has been accepted yet.
 *
 * The shell (top bar, nav, status strip) renders around it unconditionally —
 * the credential lives in a slim strip inside the header, never a fullscreen
 * overlay. Where to find the credential is stated once, in the strip; this
 * skeleton only points at it, and never prints zeros that were never
 * measured.
 */
function PanelKeySkeleton({ isDark }: { isDark: boolean }) {
  const { t } = useLang();
  const cardClass = isDark
    ? 'bg-slate-900/60 border border-white/[0.08]'
    : 'bg-white/80 border border-slate-200/80';
  const textMuted = isDark ? 'text-slate-400' : 'text-slate-500';
  const textTitle = isDark ? 'text-slate-100' : 'text-slate-900';
  const pulseBlock = isDark ? 'bg-slate-700/60' : 'bg-slate-200';
  // Same four slots as the live dashboard's bento hero row, so the page
  // keeps its shape when the real cards take over.
  const slots = [
    t('skeleton.slot1'),
    t('skeleton.slot2'),
    t('skeleton.slot3'),
    t('skeleton.slot4'),
  ];
  return (
    <div className="space-y-4" aria-live="polite">
      <div className={`p-4 rounded-xl ${cardClass}`}>
        <div
          className={`text-[11px] font-mono tracking-[0.12em] mb-1.5 ${
            isDark ? 'text-sky-400' : 'text-sky-700'
          }`}
        >
          {t('onboarding.brand')}
        </div>
        <div className={`text-base font-bold ${textTitle}`}>{t('skeleton.title')}</div>
        <p className={`text-xs ${textMuted} leading-relaxed mt-1`}>
          {t('skeleton.hint')}
        </p>
      </div>
      <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3.5">
        {slots.map((label) => (
          <div key={label} className={`p-4 rounded-xl ${cardClass}`}>
            <div className={`text-xs ${textMuted}`}>{label}</div>
            <div className={`mt-3 h-7 w-20 rounded ${pulseBlock} animate-pulse`} />
            <div className={`mt-3 text-[11px] font-mono ${textMuted}`}>{t('skeleton.pending')}</div>
          </div>
        ))}
      </div>
      <div className={`p-6 rounded-xl border text-center text-xs font-mono ${cardClass} ${textMuted}`}>
        {t('skeleton.rosterPending')}
      </div>
    </div>
  );
}

function WorkspaceSkeleton({ isDark, label }: { isDark: boolean; label: string }) {
  const shellClass = isDark
    ? 'bg-slate-900/50 border-white/[0.08]'
    : 'bg-white/75 border-slate-200/80';
  const blockClass = isDark ? 'bg-slate-700/50' : 'bg-slate-200';
  return (
    <div
      role="status"
      aria-live="polite"
      className={`min-h-[420px] rounded-xl border p-5 ${shellClass}`}
    >
      <div className="animate-pulse space-y-4">
        <div className={`h-10 w-1/3 rounded-lg ${blockClass}`} />
        <div className={`h-[340px] w-full rounded-lg ${blockClass}`} />
      </div>
      <span className="sr-only">{label}</span>
    </div>
  );
}

/**
 * 添加网络弹层：首屏圆钮与顶栏切换器的「添加网络」共用一张表单。
 * 只负责外壳与标题，表单本体在 RoomKeyForm。
 */
function AddNetworkModal({
  isDark,
  onSubmit,
  onClose,
}: {
  isDark: boolean;
  onSubmit: RoomKeySubmit;
  onClose: () => void;
}) {
  const { t } = useLang();
  return (
    <div className="fixed inset-0 z-50 bg-slate-900/40 backdrop-blur-sm flex items-center justify-center p-4">
      <div className="w-full max-w-md space-y-3">
        <div className="flex items-center justify-between">
          <h3
            className={`text-base font-bold ${
              isDark ? 'text-slate-100' : 'text-slate-900'
            }`}
          >
            {t('modal.title')}
          </h3>
          <button
            onClick={onClose}
            aria-label={t('common.close')}
            className={`p-1 rounded cursor-pointer ${
              isDark
                ? 'text-slate-400 hover:text-slate-100'
                : 'text-slate-400 hover:text-slate-700'
            }`}
          >
            <X className="w-4 h-4" />
          </button>
        </div>
        <RoomKeyForm
          isDark={isDark}
          submitLabel={t('common.saveAndConnect')}
          onSubmit={onSubmit}
          onCancel={onClose}
        />
      </div>
    </div>
  );
}

export default function App() {
  const { t } = useLang();
  useSyncExternalStore(
    subscribeCoordinateFlags,
    getCoordinateFlagsVersion,
    getCoordinateFlagsVersion
  );
  const [activeWorkspace, setActiveWorkspace] = useState<
    'standard' | 'cockpit' | 'spec' | 'boundary'
  >('standard');  // The roster starts EMPTY: the cockpit shows the real devices as soon as
  // the first answer arrives, and never paints the prototype's demo
  // numbers in the meantime.
  const [roster, setMeshData] = useState<MeshApiResponse>(EMPTY_ROSTER);
  const meshData = useMemo(() => localizeRoster(roster, t), [roster, t]);
  useEffect(() => {
    if (meshData.members.length > 0) void preloadCoordinateFlags();
  }, [meshData]);
  const [history, setHistory] = useState<RttHistory>(() => new Map());
  // 网络列表：本浏览器保存的各网络接入凭证（每条 = 接入点地址 + 面板凭证）。
  // 还没有任何凭证时，整个页面就是「添加网络」首屏。
  const [keyring, setKeyring] = useState<{ entries: KeyringEntry[]; activeId: string | null }>(
    () => loadKeyring()
  );
  // 登录首屏探测到 404 后置位：本部署未配置面板登录，此后钥匙串清空时
  // 直接回落「添加网络」首屏，不再闪登录页（旧行为）。
  const [loginUnavailable, setLoginUnavailable] = useState<boolean>(false);
  // 默认网络名在 storage 里是词典 key 哨兵（DEFAULT_NETWORK_NAME，语言
  // 无关）；展示层在这里换成当前语言的文本，语言切换即时跟随。其余网络
  // 名是用户输入原文，原样透传。持久化始终走 keyring 里的原始条目，译文
  // 不落盘。
  const displayEntries = useMemo(
    () =>
      keyring.entries.map((e) =>
        e.name === DEFAULT_NETWORK_NAME ? { ...e, name: t('data.defaultNetwork') } : e
      ),
    [keyring.entries, t]
  );
  const activeEntry = keyring.entries.find((e) => e.id === keyring.activeId) ?? null;
  // 401 旗标只属于当前网络：切换时清零重测。
  const [needsToken, setNeedsToken] = useState<boolean>(false);
  const [liveError, setLiveError] = useState<string | null>(null);
  const [tokenInput, setTokenInput] = useState<string>('');
  const [showAddRoomModal, setShowAddRoomModal] = useState<boolean>(false);
  // 设置弹层（顶栏齿轮）：语言 / 主题 / 使用指引。首屏时由 OnboardingRoom
  // 直接展开同一块面板，不经弹层。
  const [showSettings, setShowSettings] = useState<boolean>(false);
  const settingsRef = useRef<HTMLDivElement | null>(null);
  useEffect(() => {
    if (!showSettings) return;
    const onDocClick = (e: MouseEvent) => {
      if (settingsRef.current && !settingsRef.current.contains(e.target as Node)) {
        setShowSettings(false);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    return () => document.removeEventListener('mousedown', onDocClick);
  }, [showSettings]);
  const lastGood = useRef<MeshApiResponse | null>(null);
  const refresh = useRef<() => void>(() => {});
  const [limit, setLimit] = useState<PanelLimit | null>(null);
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

  // One request and one timer per active credential. A new entry owns a
  // new signal even on A -> B -> A, when comparing IDs would not suffice.
  useEffect(() => {
    if (!activeEntry) return;
    const controller = new AbortController();
    const { signal } = controller;
    let cancelTimer: (() => void) | undefined;
    let fetching = false;
    const poll = async () => {
      if (fetching || signal.aborted) return;
      cancelTimer?.();
      fetching = true;
      setIsFetchingApi(true);
      try {
        const result = await fetchLiveRoster(lastGood.current, activeEntry, signal);
        if (signal.aborted) return;
        const { data, needsToken, error, limit } = result;
        if (!error && !limit) {
          const changed = lastGood.current && lastGood.current.account_id !== data.account_id;
          setHistory(previous => observeRtt(changed ? new Map() : previous, data));
          lastGood.current = data;
        }
        setMeshData(data);
        setLimit(limit ?? null);
        setNeedsToken(needsToken);
        setLiveError(error);
        if (data.retry_in_seconds) setRetryCountdown(data.retry_in_seconds);
        // A rejected key cannot fix itself. Wait for user input on 401.
        if (!needsToken || limit) {
          cancelTimer = scheduleAt(limit?.retryAt ?? Date.now() + LIVE_POLL_MS, poll);
        }
      } catch (err) {
        if (!signal.aborted) throw err;
      } finally {
        fetching = false;
        if (!signal.aborted) setIsFetchingApi(false);
      }
    };
    refresh.current = poll;
    poll();
    return () => {
      controller.abort();
      cancelTimer?.();
    };
  }, [activeEntry]);

  // Store the panel credential from the header strip into the ACTIVE
  // network's entry and immediately retry that network's roster. On success
  // the strip removes itself (needsToken false, credential accepted); on
  // rejection the strip stays and shows why.
  const submitPanelKey = useCallback(() => {
    const key = tokenInput.trim();
    // 空提交直接忽略：把好凭证误存成空串等于自己拔钥匙。
    if (!key) return;
    const current = activeEntry;
    if (!current) return;
    const updated = { ...current, token: key };
    setHistory(new Map());
    const entries = keyring.entries.map((e) => (e.id === current.id ? updated : e));
    setKeyring({ entries, activeId: current.id });
    persistKeyring(entries, current.id);
    setTokenInput('');
  }, [keyring.entries, activeEntry, tokenInput]);

  // 接入一张网络：数据、分区/设备/团队选择、错误与 401 旗标全部清零——
  // 切换即离开旧网络，两者数据互不混用。
  const enterRoom = useCallback(
    (entries: KeyringEntry[], activeId: string | null) => {
      if (activeId === keyring.activeId) return;
      setKeyring({ entries, activeId });
      persistKeyring(entries, activeId);
      setMeshData(EMPTY_ROSTER);
      setHistory(new Map());
      lastGood.current = null;
      setLimit(null);
      setTokenInput('');
      setSelectedZoneId(null);
      setSelectedDeviceId(null);
      setSelectedTeamId(null);
      // 团队筛选是会话级残留（sessionStorage）：换网络清掉，旧网络的
      // 筛选选择不该默认套在新网络上。
      try {
        window.sessionStorage.removeItem('cmesh.teamfilter');
      } catch {
        /* 私密模式 */
      }
      setNeedsToken(false);
      setLiveError(null);
    },
    [keyring.activeId]
  );

  const addRoom = useCallback(
    (name: string, baseUrl: string, token: string) => {
      const entry = makeEntry(name, baseUrl, token);
      enterRoom([...keyring.entries, entry], entry.id);
      setShowAddRoomModal(false);
    },
    [keyring.entries, enterRoom]
  );

  const removeRoom = useCallback(
    (id: string) => {
      const entries = keyring.entries.filter((e) => e.id !== id);
      if (id === keyring.activeId) {
        // 移除当前网络 → 落到剩余第一个；清空后回到添加网络首屏。
        enterRoom(entries, entries[0]?.id ?? null);
      } else {
        setKeyring({ entries, activeId: keyring.activeId });
        persistKeyring(entries, keyring.activeId);
      }
    },
    [keyring, enterRoom]
  );

  // 登录成功：登记「本来源」会话条目并立即接入（复用 enterRoom 的清零
  // 语义）。取数从此走同源会话 cookie，见 panelRequest 的凭证契约。
  const loginSuccess = useCallback(() => {
    const entry = makeSessionEntry();
    enterRoom([...keyring.entries, entry], entry.id);
  }, [keyring.entries, enterRoom]);

  // 登录探测/提交答 404：本部署未配置面板登录。原地回落「添加网络」
  // 首屏并直接打开添加弹层——与旧部署的首屏动作一致。引用需稳定
  // （LoginScreen 的探测 effect 依赖它），故用空依赖的 useCallback。
  const loginFallback = useCallback(() => {
    setLoginUnavailable(true);
    setShowAddRoomModal(true);
  }, []);

  // 会话过期（会话条目收到 401）：清掉本来源条目 → 钥匙串清空时回登录
  // 页（enterRoom 的清零语义顺带清数据与各选择）；剩余令牌条目时落到
  // 剩余第一个，与 removeRoom 的落点语义一致。
  const expireSession = useCallback(() => {
    const entries = keyring.entries.filter((e) => !isSessionEntry(e));
    enterRoom(entries, entries[0]?.id ?? null);
  }, [keyring.entries, enterRoom]);

  // 会话条目被节点拒绝（401）即会话过期：回登录页，而不是令牌钥匙条。
  useEffect(() => {
    if (needsToken && activeEntry !== null && isSessionEntry(activeEntry)) {
      expireSession();
    }
  }, [needsToken, activeEntry, expireSession]);

  // 退出登录：尽力通知服务端结束会话（失败以本地清理为准），删掉本来源
  // 条目并清态；剩余令牌条目时落到剩余第一个，否则回登录页。
  const logout = useCallback(() => {
    void fetch('/api/logout', { method: 'POST', credentials: 'same-origin' }).catch(
      () => {}
    );
    const entries = keyring.entries.filter((e) => !isSessionEntry(e));
    enterRoom(entries, entries[0]?.id ?? null);
  }, [keyring.entries, enterRoom]);

  const hasSessionEntry = keyring.entries.some(isSessionEntry);

  // Automatic retry countdown when the discovery node is unreachable.
  useEffect(() => {
    if (needsToken || limit || meshData.discovery_status !== 'disconnected_cached') return;
    const timer = window.setInterval(() => {
      setRetryCountdown((prev) => (prev <= 1 ? Math.round(LIVE_POLL_MS / 1000) : prev - 1));
    }, 1000);
    return () => clearInterval(timer);
  }, [meshData.discovery_status, needsToken, limit]);

  const handleTriggerCommEvent = (fromId: string, toId: string, label: string) => {
    setActiveCommEvent({ fromId, toId, label });
    window.setTimeout(() => {
      setActiveCommEvent((current) => (current?.label === label ? null : current));
    }, 4500);
  };

  const onlineCount = meshData.members.filter((m) => m.online).length;
  const totalCount = meshData.members.length;
  const hasRooms = keyring.entries.length > 0;
  // The header strip asks for the key whenever the ACTIVE room's key is
  // missing or refused, or nothing ever loaded and the last fetch failed
  // (so the page can say why it is empty). Once a roster is on screen,
  // ordinary errors fall back to the cached banner instead.
  // 会话条目（auth:'session'）不参与令牌钥匙条：它没有令牌可补，401 由
  // 上面的过期逻辑接手回登录页；token === '' 是它的常态而非缺钥匙。
  // 纯取数失败的提示分支（liveError 且无任何数据）保持原样。
  const sessionActive = activeEntry !== null && isSessionEntry(activeEntry);
  const showKeyStrip =
    hasRooms &&
    ((needsToken && !sessionActive) ||
      (activeEntry !== null && activeEntry.token === '' && !sessionActive) ||
      (liveError !== null && totalCount === 0));
  // True only when the strip condition holds AND no roster ever arrived.
  // With a last-good roster in hand (key revoked mid-session) the
  // dashboards stay visible behind the cached banner instead of being
  // swapped for the skeleton — the strip carries the "needs key" message.
  const waitingForRoster = !!limit && !meshData.is_cached;
  const panelLocked = waitingForRoster || (showKeyStrip && totalCount === 0);

  const normalizedIntensity = Math.max(0, Math.min(1, ambientIntensity / 100));
  const speedMultiplier = Math.max(0.25, 0.4 + normalizedIntensity * 1.1);

  // 还没有任何凭证：整页即登录首屏（探测到服务端答 404 = 未配置面板
  // 登录时，原地回落「添加网络」首屏——未配置登录的部署首屏行为不变）。
  // 页壳与数据区一概不渲染；登录成功或保存第一条凭证后立即接入。
  if (!hasRooms) {
    return (
      <div
        style={
          {
            '--cmesh-orb-intensity': normalizedIntensity,
            '--cmesh-orb-speed': speedMultiplier,
          } as React.CSSProperties
        }
        className={`min-h-screen flex flex-col transition-colors duration-500 relative overflow-x-hidden ${
          resolvedDark ? 'bg-[#050912] text-slate-100' : 'bg-[#EEF4FA] text-slate-900'
        }`}
      >
        <div aria-hidden="true" className="pointer-events-none fixed inset-0 overflow-hidden z-0">
          <div
            className={`absolute inset-0 ${
              resolvedDark ? 'cmesh-fluid-gradient-dark' : 'cmesh-fluid-gradient-light'
            }`}
            style={{
              opacity: Math.max(0.2, normalizedIntensity * 0.85),
              animationPlayState: ambientIntensity === 0 ? 'paused' : 'running',
            }}
          />
        </div>
        <main className="relative z-10 flex-1 flex items-center justify-center max-w-[1440px] w-full mx-auto px-6 py-10">
          {loginUnavailable ? (
            <div className="w-full max-w-4xl mx-auto space-y-3">
              <div
                role="status"
                className={`mx-auto max-w-md rounded-xl border px-4 py-2.5 text-xs text-center ${
                  resolvedDark
                    ? 'border-white/[0.08] bg-slate-900/60 text-slate-300'
                    : 'border-slate-200/80 bg-white/80 text-slate-600'
                }`}
              >
                {t('login.fallbackHint')}
              </div>
              <OnboardingRoom
                isDark={resolvedDark}
                onAdd={() => setShowAddRoomModal(true)}
                colorSchemePref={colorSchemePref}
                onChangeColorSchemePref={setColorSchemePref}
              />
              {showAddRoomModal && (
                <AddNetworkModal
                  isDark={resolvedDark}
                  onSubmit={addRoom}
                  onClose={() => setShowAddRoomModal(false)}
                />
              )}
            </div>
          ) : (
            <LoginScreen
              isDark={resolvedDark}
              colorSchemePref={colorSchemePref}
              onChangeColorSchemePref={setColorSchemePref}
              onSuccess={loginSuccess}
              onUnavailable={loginFallback}
            />
          )}
        </main>
      </div>
    );
  }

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
            isGlassDarkShell ? 'bg-violet-500/22' : 'bg-fuchsia-400/26'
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
          className={`text-base font-bold whitespace-nowrap shrink-0 ${
            isGlassDarkShell ? 'text-white' : 'text-slate-900'
          }`}
        >
          {t('dash.title')}
        </a>

        {/* Zone 2: Navigation — collapses into a dropdown below 768px */}
        <nav
          className={`hidden sm:flex items-center gap-6 text-xs font-medium ${
            isGlassDarkShell ? 'text-slate-400' : 'text-slate-600'
          }`}
        >
          {[
            { key: 'standard' as const, label: t('nav.standard') },
            { key: 'cockpit' as const, label: t('nav.topology') },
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
            aria-label={t('nav.menu')}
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
                {t('nav.standard')}
              </button>
              <button
                onClick={() => {
                  setActiveWorkspace('cockpit');
                  setShowMobileNavMenu(false);
                }}
                className="block w-full text-left px-3 py-2 text-xs cursor-pointer hover:bg-sky-500/10"
              >
                {t('nav.topology')}
              </button>
              {/* Secondary controls parked in the mobile drawer */}
              <div
                className={`px-3 py-2 border-t space-y-2 ${
                  isGlassDarkShell ? 'border-white/10' : 'border-slate-200'
                }`}
              >
                <div className="text-[11px] font-mono opacity-75">{t('nav.intensity')}</div>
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

        {/* Zone 3: Room switcher (keyring) + icon controls */}
        <div className="flex min-w-0 items-center gap-2">
          {/* 多网络切换器：点击即切换——切换即离开旧网络，旧网络数据
              清空后载入新网络。 */}
          <RoomSwitcher
            isDark={isGlassDarkShell}
            entries={displayEntries}
            activeId={keyring.activeId}
            onSelect={(id) => enterRoom(keyring.entries, id)}
            onAdd={() => setShowAddRoomModal(true)}
            onRemove={removeRoom}
            onLogout={hasSessionEntry ? logout : undefined}
          />

          {/* Fluid intensity: settings/gear-adjacent popover, desktop only (out of top bar on mobile — lives in the mobile menu) */}
          <div
            className={`hidden md:flex items-center gap-1.5 px-2.5 py-1 rounded-lg border text-xs ${
              isGlassDarkShell
                ? 'bg-slate-900/80 border-white/10 text-slate-300'
                : 'bg-slate-100/90 border-slate-200/80 text-slate-600'
            }`}
            title={t('nav.intensityHover')}
          >
            <input
              type="range"
              min={0}
              max={100}
              step={5}
              value={ambientIntensity}
              onChange={(e) => setAmbientIntensity(parseInt(e.target.value, 10))}
              className="w-16 accent-sky-500 cursor-pointer"
              aria-label={t('nav.intensity')}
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
                ? t('theme.titleLight')
                : colorSchemePref === 'dark'
                ? t('theme.titleDark')
                : t('theme.titleAuto')
            }
            aria-label={t('theme.toggleAria')}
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

          {/* Settings (gear): language first, then theme, then the guide —
              same panel the first screen shows by default. */}
          <div className="relative" ref={settingsRef}>
            <button
              onClick={() => setShowSettings(!showSettings)}
              title={t('settings.title')}
              aria-label={t('settings.title')}
              className={`p-1.5 rounded-lg border cursor-pointer ${
                isGlassDarkShell
                  ? 'bg-slate-900/80 border-white/10 text-slate-300'
                  : 'bg-slate-100/90 border-slate-200/80 text-slate-600'
              }`}
            >
              <SettingsIcon className="w-4 h-4" />
            </button>
            {showSettings && (
              <div
                className={`absolute -right-10 top-full mt-2 w-[444px] max-w-[calc(100vw-2rem)] max-h-[80dvh] overflow-auto rounded-xl border shadow-xl z-50 ${
                  isGlassDarkShell
                    ? 'bg-slate-900 border-white/10 text-slate-200'
                    : 'bg-white border-slate-200 text-slate-900'
                }`}
              >
                <div
                  className={`px-4 py-2.5 border-b text-xs font-semibold ${
                    isGlassDarkShell
                      ? 'border-white/10 text-slate-100'
                      : 'border-slate-200 text-slate-900'
                  }`}
                >
                  {t('settings.title')}
                </div>
                <div className="p-4">
                  <SettingsPanel
                    isDark={isGlassDarkShell}
                    colorSchemePref={colorSchemePref}
                    onChangeColorSchemePref={setColorSchemePref}
                  />
                </div>
              </div>
            )}
          </div>

          {/* Sync: icon button with accessible title */}
          <button
            onClick={() => refresh.current()}
            disabled={!!limit || isFetchingApi}
            title={t('sync.title')}
            aria-label={t('sync.title')}
            className={`p-1.5 rounded-lg transition-colors cursor-pointer disabled:cursor-wait disabled:opacity-60 shrink-0 ${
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
            below stays fully interactive; data loads once the credential is
            accepted and the strip disappears on its own. It names only the
            panel credential (X-Panel-Token), which reads this dashboard;
            joining the network is a separate invite code that never appears
            here. */}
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
              {t('strip.prompt1')}
              <span className="font-mono">panel token</span>
              {t('strip.prompt2')}
            </span>
            {liveError && (
              <span
                className={`${
                  isGlassDarkShell ? 'text-amber-300' : 'text-amber-700'
                } font-medium`}
              >
                {/* 数据层的已知错误是词典 key（data.* 分区），未知错误透传
                    原始消息；t() 对未知 key 原样返回，两种情况统一在此翻译。 */}
                {t(liveError as TKey)}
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
                placeholder={t('form.credentialPlaceholder')}
                className={`w-52 sm:w-64 min-w-0 rounded-lg border px-2.5 py-1.5 font-mono text-xs ${
                  isGlassDarkShell
                    ? 'border-white/15 bg-slate-950 text-slate-100 placeholder:text-slate-400'
                    : 'border-slate-300 bg-slate-50 text-slate-900 placeholder:text-slate-400'
                }`}
              />
              <button
                onClick={submitPanelKey}
                className="rounded-lg bg-sky-600 hover:bg-sky-700 text-white text-xs font-semibold px-3.5 py-1.5 cursor-pointer whitespace-nowrap"
              >
                {t('common.loadData')}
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
              {panelLocked ? '—' : meshData.network_name || '—'}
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
              {limit
                ? t('status.rateLimited')
                : panelLocked
                ? `○ ${t('status.notConnected')}`
                : meshData.is_cached
                ? `▲ ${t('status.cached')}`
                : `● ${t('status.live')}`}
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
              {t('status.online')}
            </span>
          </div>
        </div>
      </section>

      {/* ================= 3. DISCOVERY NODE LOST / CACHED SNAPSHOT WARNING BANNER ================= */}
      {/* Gated on members.length: a 401 with no roster ever loaded also
          produces is_cached=true, but "cached data" would be a lie when
          there is nothing cached — the key strip covers that case. */}
      {limit && (
        <div className={`border-b px-6 py-2.5 text-xs ${isGlassDarkShell
          ? 'bg-amber-400/[0.06] border-amber-400/20 text-amber-100'
          : 'bg-amber-50 border-amber-200 text-amber-950'}`}>
          <div className="max-w-[1440px] mx-auto flex items-center gap-2">
            <AlertTriangle className="w-4 h-4 shrink-0" />
            <span>
              <RetryNotice limit={limit} />{' '}
              {meshData.is_cached && t('banner.snapshot', { version: meshData.roster_version })}
            </span>
          </div>
        </div>
      )}
      {!limit && !needsToken && meshData.is_cached && meshData.members.length > 0 && (
        <div
          className={`border-b px-6 py-2.5 ${
            isGlassDarkShell
              ? 'bg-amber-400/[0.06] border-amber-400/20 text-amber-100'
              : 'bg-amber-50 border-amber-200 text-amber-950'
          }`}
        >
          <div className="max-w-[1440px] mx-auto flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs">
            <div className="flex items-center gap-2 min-w-0">
              <AlertTriangle
                className={`w-4 h-4 shrink-0 ${isGlassDarkShell ? 'text-amber-400' : 'text-amber-600'}`}
              />
              <span>
                <strong>{t('banner.title')}</strong> (v{meshData.roster_version} · {meshData.generated_at.slice(11, 19)} UTC) ·{' '}
                {t('banner.unaffected')} {t('banner.retryIn', { seconds: retryCountdown })}
              </span>
            </div>
            <button
              onClick={() => refresh.current()}
              disabled={isFetchingApi}
              className={`px-3 py-1 text-white rounded font-medium shrink-0 cursor-pointer whitespace-nowrap ${
                isGlassDarkShell ? 'bg-amber-600 hover:bg-amber-500' : 'bg-amber-700 hover:bg-amber-800'
              }`}
            >
              {t('banner.retry')}
            </button>
          </div>
        </div>
      )}

      {/* ================= 4. MAIN WORKSPACE CONTENT ================= */}
      {/* The key strip lives in the header; the workspace below renders
          unconditionally. While no key has been accepted (and no roster ever
          arrived) the data workspaces are replaced by the skeleton with its
          honest per-slot copy — the page never locks. */}
      <main className="relative z-10 flex-1 max-w-[1440px] w-full mx-auto px-2 sm:px-6 py-5">
        {/* MODE 1: STANDARD MINIMALIST PROBE DASHBOARD (UNIFIED GLASSMORPHISM) */}
        {waitingForRoster && <p className="text-center text-sm text-slate-500">{t('skeleton.rosterPending')}</p>}
        {activeWorkspace === 'standard' && panelLocked && !waitingForRoster && (
          <PanelKeySkeleton isDark={isGlassDarkShell} />
        )}
        {activeWorkspace === 'standard' && !panelLocked && (
          <MinimalistProbeDashboard
            history={history}
            key={keyring.activeId}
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
        {activeWorkspace === 'cockpit' && panelLocked && !waitingForRoster && (
          <PanelKeySkeleton isDark={isGlassDarkShell} />
        )}
        {activeWorkspace === 'cockpit' && !panelLocked && (
          <div className="flex flex-col lg:flex-row items-stretch gap-5 min-h-[640px]">
            <div className="flex-1 flex flex-col min-w-0">
              <Suspense
                fallback={
                  <WorkspaceSkeleton isDark={isGlassDarkShell} label={t('skeleton.pending')} />
                }
              >
                <LazyIsometricMeshCockpit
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
              </Suspense>
            </div>

            <NestedHierarchyInspector
              history={history}
              key={keyring.activeId}
              limit={limit}
              meshData={meshData}
              selectedZoneId={selectedZoneId}
              selectedDeviceId={selectedDeviceId}
              onSelectZone={(zId) => setSelectedZoneId(zId)}
              onSelectDevice={(dId) => setSelectedDeviceId(dId)}
              roomEndpoint={{ baseUrl: activeEntry?.baseUrl ?? '', token: activeEntry?.token ?? '' }}
            />
          </div>
        )}

        {activeWorkspace === 'spec' && (
          <Suspense
            fallback={<WorkspaceSkeleton isDark={isGlassDarkShell} label={t('skeleton.pending')} />}
          >
            <LazyDesignSystemManual
              onApplyScenarioAndJump={() => {
                setActiveWorkspace('standard');
              }}
            />
          </Suspense>
        )}

        {activeWorkspace === 'boundary' && (
          <div className="space-y-6 pb-10">
            <div className="bg-white border border-slate-200 rounded-lg p-6 space-y-4 text-slate-900">
              <div className="flex items-center justify-between">
                <div>
                  <div className="text-xs font-mono text-sky-700 font-semibold">
                    {t('boundary.heading')}
                  </div>
                  <h2 className="text-xl font-bold text-slate-900 mt-1">
                    {t('boundary.title')}
                  </h2>
                </div>
                <div className="flex items-center gap-2">
                  <button
                    onClick={() => setActiveWorkspace('standard')}
                    className="px-3.5 py-1.5 bg-slate-100 hover:bg-slate-200 text-slate-800 text-xs font-medium rounded cursor-pointer"
                  >
                    {t('boundary.backStandard')}
                  </button>
                  <button
                    onClick={() => setActiveWorkspace('cockpit')}
                    className="px-3.5 py-1.5 bg-slate-900 text-white text-xs font-medium rounded cursor-pointer"
                  >
                    {t('boundary.toTopology')}
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
                <div className="space-y-2">
                  <div className="flex items-center justify-between text-xs font-mono text-slate-600">
                    <span>{t('boundary.getRoster')}</span>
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
                      <span>{t('boundary.part1Title')}</span>
                    </div>
                    <p className="text-slate-600 leading-relaxed">{t('boundary.part1Intro')}</p>
                    <ul className="space-y-1 font-mono text-[11px] text-slate-800 pl-2">
                      <li>· {t('boundary.cap1')}</li>
                      <li>· {t('boundary.cap2')}</li>
                      <li>· {t('boundary.cap3')}</li>
                      <li>· {t('boundary.cap4')}</li>
                      <li>· {t('boundary.cap5')}</li>
                      <li>· {t('boundary.cap6')}</li>
                    </ul>
                  </div>

                  <div className="p-4 bg-amber-50/60 border border-amber-200 rounded-md space-y-2">
                    <div className="font-bold text-amber-950 text-sm flex items-center gap-1.5">
                      <Info className="w-4 h-4 text-amber-600" />
                      <span>{t('boundary.part2Title')}</span>
                    </div>
                    <ul className="space-y-1 text-amber-900 pl-2">
                      {/* 预留能力条目按 strip.prompt1/2 的先例拆两段：粗体标题
                          一段，冒号起头的描述一段，标点归描述段管，随语言走。 */}
                      <li>· <strong>{t('boundary.reserved1Title')}</strong>{t('boundary.reserved1Desc')}</li>
                      <li>· <strong>{t('boundary.reserved2Title')}</strong>{t('boundary.reserved2Desc')}</li>
                      <li>· <strong>{t('boundary.reserved3Title')}</strong>{t('boundary.reserved3Desc')}</li>
                    </ul>
                  </div>
                </div>
              </div>
            </div>
          </div>
        )}
      </main>

      {/* ================= ADD A NETWORK (keyring) ================= */}
      {/* 顶栏切换器的「添加网络」打开；与首屏圆钮共用同一张弹层。 */}
      {showAddRoomModal && (
        <AddNetworkModal
          isDark={isGlassDarkShell}
          onSubmit={addRoom}
          onClose={() => setShowAddRoomModal(false)}
        />
      )}
    </div>
  );
}

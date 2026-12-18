import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Cpu,
  LayoutDashboard,
  ListChecks,
  LogOut,
  Menu,
  Moon,
  RefreshCw,
  Settings,
  Sun,
  Users,
  Zap,
} from 'lucide-react';
import {
  Account,
  AuthStatus,
  DashboardStats,
  Plan,
  RuntimeMetrics,
  RuntimeSettings,
  TikuModel,
  api,
} from './api/client';
import { AppearanceProvider, useAppearance } from './theme/appearance';
import { LoginPage } from './pages/LoginPage';
import { DashboardPage, LiveLogItem } from './pages/DashboardPage';
import { AccountsPage } from './pages/AccountsPage';
import { PlansPage } from './pages/PlansPage';
import { TikuPage } from './pages/TikuPage';
import { SettingsPage } from './pages/SettingsPage';

type NavPage = 'dashboard' | 'accounts' | 'plans' | 'tiku' | 'settings';

interface ToastItem {
  id: number;
  message: string;
  isError?: boolean;
}

const navItems: { id: NavPage; label: string; icon: typeof LayoutDashboard }[] = [
  { id: 'dashboard', label: '运行总览', icon: LayoutDashboard },
  { id: 'accounts', label: '账号与课程', icon: Users },
  { id: 'plans', label: '学习计划', icon: ListChecks },
  { id: 'tiku', label: '题库与模型', icon: Cpu },
  { id: 'settings', label: '系统设置', icon: Settings },
];

function ConsoleApp() {
  const { resolvedTheme, setMode } = useAppearance();
  const [authStatus, setAuthStatus] = useState<AuthStatus | null>(null);
  const [page, setPage] = useState<NavPage>('dashboard');
  const [menuOpen, setMenuOpen] = useState(false);

  const [stats, setStats] = useState<DashboardStats | null>(null);
  const [metrics, setMetrics] = useState<RuntimeMetrics | null>(null);
  const [settings, setSettings] = useState<RuntimeSettings | null>(null);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [plans, setPlans] = useState<Plan[]>([]);
  const [models, setModels] = useState<TikuModel[]>([]);
  const [slots, setSlots] = useState<Record<string, string>>({});
  const [protocols, setProtocols] = useState<string[]>(['openai-chat', 'anthropic-messages', 'gemini-generate-content', 'ollama-chat']);

  const [sseOnline, setSseOnline] = useState(false);
  const [taskTick, setTaskTick] = useState(0);
  const [liveLogs, setLiveLogs] = useState<LiveLogItem[]>([]);
  const [toasts, setToasts] = useState<ToastItem[]>([]);
  const toastSeq = useRef(0);
  const accRefreshTimer = useRef<number | null>(null);
  const planRefreshTimer = useRef<number | null>(null);

  const notify = useCallback((message: string, isError = false) => {
    const id = ++toastSeq.current;
    setToasts((prev) => [...prev, { id, message, isError }]);
    setTimeout(() => {
      setToasts((prev) => prev.filter((item) => item.id !== id));
    }, 3600);
  }, []);

  const pushLog = useCallback((message: string, tone: LiveLogItem['tone'] = 'info') => {
    setLiveLogs((prev) => [
      { id: `${Date.now()}-${Math.random()}`, time: new Date().toISOString(), message, tone },
      ...prev.slice(0, 39),
    ]);
  }, []);

  const loadAuth = useCallback(async () => {
    try {
      const status = await api.authStatus();
      setAuthStatus(status);
    } catch {
      setAuthStatus({ initialized: true, authenticated: false, version: '' });
    }
  }, []);

  const loadAll = useCallback(async () => {
    try {
      const [dashRes, accRes, planRes, modelRes] = await Promise.all([
        api.dashboard(),
        api.listAccounts(),
        api.listPlans(),
        api.listTikuModels(),
      ]);
      setStats(dashRes.stats);
      setMetrics(dashRes.metrics);
      setSettings(dashRes.settings);
      setAccounts(accRes.accounts);
      setPlans(planRes.plans);
      setModels(modelRes.models);
      setSlots(modelRes.slots);
      setProtocols(modelRes.protocols);
      setTaskTick((v) => v + 1);
    } catch {
      // 鉴权失效时回落登录态
      loadAuth();
    }
  }, [loadAuth]);

  const refreshAccounts = useCallback(async () => {
    try {
      const [accRes, dashRes] = await Promise.all([api.listAccounts(), api.dashboard()]);
      setAccounts(accRes.accounts);
      setStats(dashRes.stats);
      setMetrics(dashRes.metrics);
    } catch {}
  }, []);

  const refreshPlans = useCallback(async () => {
    try {
      const [planRes, dashRes] = await Promise.all([api.listPlans(), api.dashboard()]);
      setPlans(planRes.plans);
      setStats(dashRes.stats);
      setMetrics(dashRes.metrics);
      setTaskTick((v) => v + 1);
    } catch {}
  }, []);

  const refreshModels = useCallback(async () => {
    try {
      const res = await api.listTikuModels();
      setModels(res.models);
      setSlots(res.slots);
      setProtocols(res.protocols);
    } catch {}
  }, []);

  const scheduleRefreshAccounts = useCallback(() => {
    if (accRefreshTimer.current !== null) return;
    accRefreshTimer.current = window.setTimeout(() => {
      accRefreshTimer.current = null;
      refreshAccounts();
    }, 250);
  }, [refreshAccounts]);

  const scheduleRefreshPlans = useCallback(() => {
    if (planRefreshTimer.current !== null) return;
    planRefreshTimer.current = window.setTimeout(() => {
      planRefreshTimer.current = null;
      refreshPlans();
    }, 250);
  }, [refreshPlans]);

  useEffect(() => {
    loadAuth();
  }, [loadAuth]);

  useEffect(() => {
    if (!authStatus?.authenticated) return;
    loadAll();

    const es = new EventSource('/api/v1/events', { withCredentials: true });
    es.onopen = () => setSseOnline(true);
    es.onerror = () => setSseOnline(false);

    es.addEventListener('connected', (e) => {
      setSseOnline(true);
      try {
        const data = JSON.parse((e as MessageEvent).data);
        if (data.metrics) setMetrics(data.metrics);
      } catch {}
    });

    es.addEventListener('sync.progress', (e) => {
      try {
        const data = JSON.parse((e as MessageEvent).data);
        if (data.message) pushLog(data.message, data.status === 'error' ? 'amber' : 'info');
      } catch {}
      scheduleRefreshAccounts();
    });

    es.addEventListener('task.progress', (e) => {
      try {
        const data = JSON.parse((e as MessageEvent).data);
        if (data.note) pushLog(data.note, 'info');
      } catch {}
      setTaskTick((v) => v + 1);
    });

    es.addEventListener('task.updated', () => {
      scheduleRefreshPlans();
    });

    es.addEventListener('plan.updated', () => {
      scheduleRefreshPlans();
    });

    es.addEventListener('plan.archived', () => {
      scheduleRefreshPlans();
    });

    es.addEventListener('account.updated', () => {
      scheduleRefreshAccounts();
    });

    es.addEventListener('account.deleted', () => {
      scheduleRefreshAccounts();
      scheduleRefreshPlans();
    });

    es.addEventListener('settings.updated', (e) => {
      try {
        const data = JSON.parse((e as MessageEvent).data);
        if (data.settings) setSettings(data.settings);
      } catch {}
    });

    return () => {
      es.close();
      setSseOnline(false);
      if (accRefreshTimer.current !== null) {
        window.clearTimeout(accRefreshTimer.current);
        accRefreshTimer.current = null;
      }
      if (planRefreshTimer.current !== null) {
        window.clearTimeout(planRefreshTimer.current);
        planRefreshTimer.current = null;
      }
    };
  }, [authStatus?.authenticated, loadAll, pushLog, scheduleRefreshAccounts, scheduleRefreshPlans]);

  if (!authStatus) {
    return (
      <div className="auth-page">
        <div className="muted">正在连接服务…</div>
      </div>
    );
  }

  if (!authStatus.authenticated) {
    return (
      <LoginPage
        initialized={authStatus.initialized}
        onSuccess={() => {
          setAuthStatus((prev) => (prev ? { ...prev, initialized: true, authenticated: true } : null));
        }}
      />
    );
  }

  const currentNav = navItems.find((item) => item.id === page) ?? navItems[0];

  return (
    <div className="shell">
      <div className={`sidebar-scrim ${menuOpen ? 'open' : ''}`} onClick={() => setMenuOpen(false)} />

      <aside className={`sidebar ${menuOpen ? 'open' : ''}`}>
        <div className="sidebar-brand">
          <span className="brand-mark">
            <Zap size={16} />
          </span>
          <span>ByebyeOCS Lite</span>
        </div>

        <nav className="sidebar-nav">
          {navItems.map(({ id, label, icon: Icon }) => (
            <button
              key={id}
              type="button"
              className={`nav-item ${page === id ? 'active' : ''}`}
              onClick={() => {
                setPage(id);
                setMenuOpen(false);
              }}
            >
              <Icon size={17} />
              <span>{label}</span>
              {id === 'plans' && (stats?.tasks_running ?? 0) > 0 && (
                <span className="nav-badge">{stats?.tasks_running}</span>
              )}
            </button>
          ))}
        </nav>

        <div className="sidebar-footer">
          <div className="live-pill">
            <span className={`live-dot ${sseOnline ? '' : 'offline'}`} />
            <span>{sseOnline ? '实时推送已连接' : '正在重连实时流'}</span>
          </div>
          <button
            type="button"
            className="nav-item"
            onClick={async () => {
              await api.logout();
              setAuthStatus((prev) => (prev ? { ...prev, authenticated: false } : null));
            }}
          >
            <LogOut size={16} />
            <span>退出登录</span>
          </button>
        </div>
      </aside>

      <div className="main-area">
        <header className="topbar">
          <div className="topbar-left">
            <button
              type="button"
              className="btn btn-ghost btn-icon menu-btn"
              aria-label="打开菜单"
              onClick={() => setMenuOpen((v) => !v)}
            >
              <Menu size={18} />
            </button>
            <h1 className="topbar-title">{currentNav.label}</h1>
          </div>
          <div className="topbar-actions">
            <button
              type="button"
              className="btn btn-ghost btn-icon"
              title="刷新数据"
              onClick={() => loadAll()}
            >
              <RefreshCw size={16} />
            </button>
            <button
              type="button"
              className="btn btn-ghost btn-icon"
              title="切换浅色/深色模式"
              onClick={() => setMode(resolvedTheme === 'dark' ? 'light' : 'dark')}
            >
              {resolvedTheme === 'dark' ? <Sun size={16} /> : <Moon size={16} />}
            </button>
          </div>
        </header>

        <main className="content">
          {page === 'dashboard' && (
            <DashboardPage
              stats={stats}
              metrics={metrics}
              plans={plans}
              liveLogs={liveLogs}
              onNavigate={(p) => setPage(p)}
              onRefresh={refreshPlans}
              notify={notify}
            />
          )}
          {page === 'accounts' && (
            <AccountsPage accounts={accounts} onRefreshAccounts={refreshAccounts} notify={notify} />
          )}
          {page === 'plans' && (
            <PlansPage
              accounts={accounts}
              plans={plans}
              models={models}
              taskTick={taskTick}
              onRefreshPlans={refreshPlans}
              notify={notify}
            />
          )}
          {page === 'tiku' && (
            <TikuPage
              models={models}
              slots={slots}
              protocols={protocols}
              onRefreshModels={refreshModels}
              notify={notify}
            />
          )}
          {page === 'settings' && (
            <SettingsPage
              settings={settings}
              metrics={metrics}
              onUpdated={(next) => {
                setSettings(next);
                loadAll();
              }}
              notify={notify}
            />
          )}
        </main>
      </div>

      <div className="toast-container">
        {toasts.map((t) => (
          <div key={t.id} className={`toast ${t.isError ? 'error' : ''}`}>
            {t.message}
          </div>
        ))}
      </div>
    </div>
  );
}

export default function App() {
  return (
    <AppearanceProvider>
      <ConsoleApp />
    </AppearanceProvider>
  );
}

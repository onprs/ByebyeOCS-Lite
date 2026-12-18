import { Activity, BookOpen, CheckCircle2, Cpu, Pause, Play, Plus, Users } from 'lucide-react';
import { DashboardStats, Plan, RuntimeMetrics, api, formatRelativeTime } from '../api/client';

export interface LiveLogItem {
  id: string;
  time: string;
  message: string;
  tone: 'info' | 'green' | 'amber';
}

interface Props {
  stats: DashboardStats | null;
  metrics: RuntimeMetrics | null;
  plans: Plan[];
  liveLogs: LiveLogItem[];
  onNavigate: (page: 'accounts' | 'plans' | 'tiku' | 'settings') => void;
  onRefresh: () => void;
  notify: (msg: string, isError?: boolean) => void;
}

export function DashboardPage({ stats, metrics, plans, liveLogs, onNavigate, onRefresh, notify }: Props) {
  const activePlans = plans.filter((p) => p.status === 'running' || p.status === 'paused');
  const cacheHitRate =
    stats && stats.tiku_queries > 0 ? Math.round((stats.tiku_cache_hits / stats.tiku_queries) * 100) : 0;

  const togglePlan = async (plan: Plan) => {
    try {
      if (plan.status === 'running') {
        await api.pausePlan(plan.id);
        notify(`已暂停计划「${plan.name}」`);
      } else {
        await api.resumePlan(plan.id);
        notify(`已恢复计划「${plan.name}」`);
      }
      onRefresh();
    } catch (e) {
      notify(e instanceof Error ? e.message : '操作失败', true);
    }
  };

  return (
    <div className="stack" style={{ gap: 20 }}>
      <div className="kpi-grid">
        <div className="kpi-card">
          <div className="kpi-top">
            <span>当前并发任务</span>
            <Activity size={16} />
          </div>
          <div className="kpi-value">
            {metrics?.active_tasks ?? 0}
            <span style={{ fontSize: 15, fontWeight: 500, color: 'var(--text-secondary)' }}>
              {' '}
              / {metrics?.global_concurrency ?? 16}
            </span>
          </div>
          <div className="kpi-meta">
            待执行 {stats?.tasks_pending ?? 0} 项 · 间隔 {metrics?.current_interval_ms ?? 300} ms
          </div>
        </div>

        <div className="kpi-card">
          <div className="kpi-top">
            <span>平台已确认完成</span>
            <CheckCircle2 size={16} />
          </div>
          <div className="kpi-value">{stats?.tasks_confirmed ?? 0}</div>
          <div className="kpi-meta">
            需关注 {stats?.tasks_attention ?? 0} · 平台关闭 {stats?.tasks_closed ?? 0}
          </div>
        </div>

        <div className="kpi-card">
          <div className="kpi-top">
            <span>托管账号与课程</span>
            <Users size={16} />
          </div>
          <div className="kpi-value">
            {stats?.accounts_active ?? 0}
            <span style={{ fontSize: 15, fontWeight: 500, color: 'var(--text-secondary)' }}>
              {' '}
              / {stats?.accounts_total ?? 0}
            </span>
          </div>
          <div className="kpi-meta">已同步课程 {stats?.courses_total ?? 0} 门</div>
        </div>

        <div className="kpi-card">
          <div className="kpi-top">
            <span>题库缓存与用量</span>
            <Cpu size={16} />
          </div>
          <div className="kpi-value">{cacheHitRate}%</div>
          <div className="kpi-meta">
            查询 {stats?.tiku_queries ?? 0} 次 · Token {(stats?.tiku_total_tokens ?? 0).toLocaleString()}
          </div>
        </div>
      </div>

      <div className="two-col">
        <div className="card">
          <div className="card-header">
            <div>
              <h2 className="card-title">进行中的学习计划</h2>
              <p className="card-subtitle">实时聚合每个计划的平台确认进度</p>
            </div>
            <button type="button" className="btn btn-primary btn-sm" onClick={() => onNavigate('plans')}>
              <Plus size={14} /> 管理计划
            </button>
          </div>

          {activePlans.length === 0 ? (
            <div className="empty-state">
              <BookOpen size={28} />
              <div>当前没有正在托管的学习计划</div>
              <div className="row">
                <button type="button" className="btn btn-sm" onClick={() => onNavigate('accounts')}>
                  添加学习通账号
                </button>
                <button type="button" className="btn btn-primary btn-sm" onClick={() => onNavigate('plans')}>
                  创建学习计划
                </button>
              </div>
            </div>
          ) : (
            <div className="stack">
              {activePlans.slice(0, 6).map((plan) => {
                const total = plan.progress.total;
                const pct = total > 0 ? Math.round((plan.progress.confirmed / total) * 100) : 0;
                return (
                  <div
                    key={plan.id}
                    style={{
                      border: '1px solid var(--border)',
                      borderRadius: 10,
                      padding: 14,
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 10,
                    }}
                  >
                    <div className="row-between">
                      <div style={{ minWidth: 0 }}>
                        <div style={{ fontWeight: 600 }}>{plan.name}</div>
                        <div className="muted">
                          {plan.account_name || '托管账号'} · {plan.progress.confirmed}/{total} 已确认
                          {plan.progress.attention > 0 ? ` · ${plan.progress.attention} 项需关注` : ''}
                        </div>
                      </div>
                      <div className="row">
                        <span className={`badge ${plan.status === 'running' ? 'badge-blue' : 'badge-amber'}`}>
                          {plan.status === 'running' ? '运行中' : '已暂停'}
                        </span>
                        <button type="button" className="btn btn-sm" onClick={() => togglePlan(plan)}>
                          {plan.status === 'running' ? <Pause size={13} /> : <Play size={13} />}
                          {plan.status === 'running' ? '暂停' : '恢复'}
                        </button>
                      </div>
                    </div>
                    <div className="progress-track">
                      <div className="progress-fill green" style={{ width: `${pct}%` }} />
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>

        <div className="card">
          <div className="card-header">
            <div>
              <h2 className="card-title">实时动态</h2>
              <p className="card-subtitle">
                上游累计请求 {metrics?.upstream_request_count ?? 0} · 限流退让 {metrics?.upstream_throttles ?? 0}
              </p>
            </div>
          </div>

          {liveLogs.length === 0 ? (
            <div className="empty-state">
              <Activity size={26} />
              <div>等待任务或课程同步动态…</div>
            </div>
          ) : (
            <div className="stack" style={{ gap: 8, maxHeight: 360, overflowY: 'auto' }}>
              {liveLogs.map((log) => (
                <div
                  key={log.id}
                  style={{
                    padding: '9px 12px',
                    borderRadius: 8,
                    background: 'var(--surface-subtle)',
                    display: 'flex',
                    justifyContent: 'space-between',
                    gap: 10,
                    fontSize: 13,
                  }}
                >
                  <span style={{ wordBreak: 'break-word' }}>{log.message}</span>
                  <span className="muted" style={{ flexShrink: 0 }}>
                    {formatRelativeTime(log.time)}
                  </span>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

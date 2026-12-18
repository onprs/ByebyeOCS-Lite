import React, { useEffect, useState } from 'react';
import { BookOpen, CheckCircle2, Lock, Plus, RefreshCw, Trash2, UserPlus, X } from 'lucide-react';
import { Account, Chapter, Course, api, formatRelativeTime, kindLabel } from '../api/client';

interface Props {
  accounts: Account[];
  onRefreshAccounts: () => void;
  notify: (msg: string, isError?: boolean) => void;
}

export function AccountsPage({ accounts, onRefreshAccounts, notify }: Props) {
  const [selectedAccountId, setSelectedAccountId] = useState<string>('');
  const [courses, setCourses] = useState<Course[]>([]);
  const [loadingCourses, setLoadingCourses] = useState(false);

  const [addOpen, setAddOpen] = useState(false);
  const [school, setSchool] = useState('');
  const [accountInput, setAccountInput] = useState('');
  const [password, setPassword] = useState('');
  const [autoSync, setAutoSync] = useState(true);
  const [submitting, setSubmitting] = useState(false);

  const [drawerCourse, setDrawerCourse] = useState<Course | null>(null);
  const [chapters, setChapters] = useState<Chapter[]>([]);
  const [loadingChapters, setLoadingChapters] = useState(false);

  useEffect(() => {
    if (!selectedAccountId && accounts.length > 0) {
      setSelectedAccountId(accounts[0].id);
    } else if (selectedAccountId && !accounts.some((a) => a.id === selectedAccountId)) {
      setSelectedAccountId(accounts[0]?.id ?? '');
    }
  }, [accounts, selectedAccountId]);

  useEffect(() => {
    if (!selectedAccountId) {
      setCourses([]);
      return;
    }
    let cancelled = false;
    setLoadingCourses(true);
    api
      .listAccountCourses(selectedAccountId)
      .then((res) => {
        if (!cancelled) setCourses(res.courses);
      })
      .catch((e) => {
        if (!cancelled) notify(e instanceof Error ? e.message : '读取课程失败', true);
      })
      .finally(() => {
        if (!cancelled) setLoadingCourses(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedAccountId, accounts]);

  const handleAddAccount = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!accountInput.trim() || !password) {
      notify('请填写学习通账号与密码', true);
      return;
    }
    setSubmitting(true);
    try {
      const res = await api.addAccount({
        school: school.trim(),
        account: accountInput.trim(),
        password,
        auto_sync: autoSync,
      });
      notify(`已保存学习通账号「${res.account.display_name}」`);
      setAddOpen(false);
      setSchool('');
      setAccountInput('');
      setPassword('');
      setSelectedAccountId(res.account.id);
      onRefreshAccounts();
    } catch (err) {
      notify(err instanceof Error ? err.message : '验证学习通账号失败', true);
    } finally {
      setSubmitting(false);
    }
  };

  const handleSync = async (acc: Account) => {
    try {
      await api.syncAccount(acc.id);
      notify(`已启动「${acc.display_name}」的课程同步`);
      onRefreshAccounts();
    } catch (err) {
      notify(err instanceof Error ? err.message : '启动同步失败', true);
    }
  };

  const handleDelete = async (acc: Account) => {
    if (!window.confirm(`确定移除学习通账号「${acc.display_name}」及其全部课程与计划吗？`)) return;
    try {
      await api.deleteAccount(acc.id);
      notify(`已移除账号「${acc.display_name}」`);
      onRefreshAccounts();
    } catch (err) {
      notify(err instanceof Error ? err.message : '删除失败', true);
    }
  };

  const openCourseDrawer = async (course: Course) => {
    setDrawerCourse(course);
    setChapters([]);
    setLoadingChapters(true);
    try {
      const res = await api.listCourseChapters(course.id);
      setChapters(res.chapters);
    } catch (err) {
      notify(err instanceof Error ? err.message : '读取章节目录失败', true);
    } finally {
      setLoadingChapters(false);
    }
  };

  const accountStatusBadge = (status: string) => {
    switch (status) {
      case 'active':
        return <span className="badge badge-green">会话正常</span>;
      case 'identity_invalid':
        return <span className="badge badge-red">需重新登录</span>;
      case 'verification_required':
        return <span className="badge badge-amber">需要验证</span>;
      case 'forbidden':
        return <span className="badge badge-red">访问受限</span>;
      default:
        return <span className="badge badge-neutral">{status}</span>;
    }
  };

  const selectedAccount = accounts.find((a) => a.id === selectedAccountId);

  return (
    <div className="stack" style={{ gap: 20 }}>
      <div className="card">
        <div className="card-header">
          <div>
            <h2 className="card-title">学习通托管账号</h2>
            <p className="card-subtitle">支持多账号并行托管，会话加密存储，登录密码不落盘</p>
          </div>
          <button type="button" className="btn btn-primary" onClick={() => setAddOpen(true)}>
            <UserPlus size={15} /> 添加 / 刷新账号
          </button>
        </div>

        {accounts.length === 0 ? (
          <div className="empty-state">
            <UserPlus size={28} />
            <div>还没有托管任何学习通账号</div>
            <button type="button" className="btn btn-primary btn-sm" onClick={() => setAddOpen(true)}>
              <Plus size={14} /> 立即添加账号
            </button>
          </div>
        ) : (
          <div className="cards-grid">
            {accounts.map((acc) => {
              const selected = acc.id === selectedAccountId;
              return (
                <div
                  key={acc.id}
                  onClick={() => setSelectedAccountId(acc.id)}
                  style={{
                    border: `1.5px solid ${selected ? 'var(--accent)' : 'var(--border)'}`,
                    background: selected ? 'var(--accent-soft)' : 'var(--surface)',
                    borderRadius: 12,
                    padding: 16,
                    cursor: 'pointer',
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 10,
                  }}
                >
                  <div className="row-between">
                    <div style={{ minWidth: 0 }}>
                      <div style={{ fontWeight: 650, fontSize: 15 }} className="truncate">
                        {acc.display_name}
                      </div>
                      <div className="muted truncate">
                        {acc.school ? `${acc.school} · ` : ''}
                        {acc.account_hint}
                      </div>
                    </div>
                    {accountStatusBadge(acc.status)}
                  </div>

                  {acc.last_error && <div className="alert alert-error">{acc.last_error}</div>}

                  {acc.sync_status === 'syncing' ? (
                    <div className="stack" style={{ gap: 6 }}>
                      <div className="muted">{acc.sync_message || '正在同步课程…'}</div>
                      <div className="progress-track">
                        <div className="progress-indeterminate" />
                      </div>
                    </div>
                  ) : (
                    <div className="muted">
                      课程 {acc.course_count ?? 0} 门 · 上次同步 {formatRelativeTime(acc.last_sync_at)}
                    </div>
                  )}

                  <div className="row-between" onClick={(e) => e.stopPropagation()}>
                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={acc.sync_status === 'syncing'}
                      onClick={() => handleSync(acc)}
                    >
                      <RefreshCw size={13} /> {acc.sync_status === 'syncing' ? '同步中…' : '同步课程'}
                    </button>
                    <button type="button" className="btn btn-sm btn-danger" onClick={() => handleDelete(acc)}>
                      <Trash2 size={13} /> 移除
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {selectedAccount && (
        <div className="card">
          <div className="card-header">
            <div>
              <h2 className="card-title">{selectedAccount.display_name} 的课程目录</h2>
              <p className="card-subtitle">点击任意课程卡片查看多级章节树与任务点完成状态</p>
            </div>
            <button
              type="button"
              className="btn btn-sm"
              disabled={selectedAccount.sync_status === 'syncing'}
              onClick={() => handleSync(selectedAccount)}
            >
              <RefreshCw size={13} /> 刷新课程快照
            </button>
          </div>

          {loadingCourses ? (
            <div className="empty-state">正在加载课程…</div>
          ) : courses.length === 0 ? (
            <div className="empty-state">
              <BookOpen size={26} />
              <div>暂未同步到课程，请点击右上角“刷新课程快照”</div>
            </div>
          ) : (
            <div className="cards-grid">
              {courses.map((c) => {
                const pct = c.total_tasks > 0 ? Math.round((c.completed_tasks / c.total_tasks) * 100) : 0;
                const closed = c.platform_state === 'closed';
                return (
                  <div key={c.id} className="course-card" onClick={() => openCourseDrawer(c)}>
                    <div className="course-cover">
                      {c.has_cover ? (
                        <img src={`/api/v1/courses/${c.id}/cover`} alt={c.title} loading="lazy" />
                      ) : (
                        <BookOpen size={30} color="var(--muted)" />
                      )}
                      {closed && (
                        <span
                          className="badge badge-neutral"
                          style={{ position: 'absolute', top: 10, right: 10 }}
                        >
                          已结束
                        </span>
                      )}
                    </div>
                    <div className="course-body">
                      <div style={{ fontWeight: 650 }} className="truncate" title={c.title}>
                        {c.title}
                      </div>
                      <div className="muted truncate">
                        {c.teacher || '未知教师'}
                        {c.term ? ` · ${c.term}` : ''}
                      </div>
                      <div style={{ marginTop: 'auto' }} className="stack">
                        <div className="row-between muted">
                          <span>
                            任务点 {c.completed_tasks} / {c.total_tasks}
                          </span>
                          <span>{pct}%</span>
                        </div>
                        <div className="progress-track">
                          <div className="progress-fill green" style={{ width: `${pct}%` }} />
                        </div>
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      )}

      {addOpen && (
        <div className="modal-backdrop" onClick={() => setAddOpen(false)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3 className="card-title">添加或重新验证学习通账号</h3>
              <button type="button" className="btn btn-ghost btn-icon" onClick={() => setAddOpen(false)}>
                <X size={16} />
              </button>
            </div>
            <form onSubmit={handleAddAccount}>
              <div className="modal-body">
                <div className="field">
                  <label>手机号 / 学号</label>
                  <input
                    className="input"
                    required
                    autoFocus
                    placeholder="输入学习通登录手机号或学号"
                    value={accountInput}
                    onChange={(e) => setAccountInput(e.target.value)}
                  />
                </div>
                <div className="field">
                  <label>密码</label>
                  <input
                    className="input"
                    type="password"
                    required
                    placeholder="仅用于向学习通核验并获取加密会话"
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                  />
                </div>
                <div className="field">
                  <label>学校名称（选填，使用手机号登录可留空）</label>
                  <input
                    className="input"
                    placeholder="例如：某某大学"
                    value={school}
                    onChange={(e) => setSchool(e.target.value)}
                  />
                </div>
                <label className="checkbox-row">
                  <input type="checkbox" checked={autoSync} onChange={(e) => setAutoSync(e.target.checked)} />
                  <span>验证成功后立即同步课程目录与任务点</span>
                </label>
              </div>
              <div className="modal-footer">
                <button type="button" className="btn" onClick={() => setAddOpen(false)}>
                  取消
                </button>
                <button type="submit" className="btn btn-primary" disabled={submitting}>
                  {submitting ? '正在向学习通验证…' : '验证并保存'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {drawerCourse && (
        <div className="drawer-backdrop" onClick={() => setDrawerCourse(null)}>
          <div className="drawer" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <div style={{ minWidth: 0 }}>
                <h3 className="card-title truncate">{drawerCourse.title}</h3>
                <div className="muted">
                  {drawerCourse.teacher || '未知教师'} · 任务点 {drawerCourse.completed_tasks}/{drawerCourse.total_tasks}
                </div>
              </div>
              <button type="button" className="btn btn-ghost btn-icon" onClick={() => setDrawerCourse(null)}>
                <X size={16} />
              </button>
            </div>
            <div className="modal-body" style={{ flex: 1 }}>
              {loadingChapters ? (
                <div className="empty-state">正在加载章节结构…</div>
              ) : chapters.length === 0 ? (
                <div className="empty-state">暂无章节数据，请先同步该账号课程</div>
              ) : (
                <div className="stack" style={{ gap: 10 }}>
                  {chapters.map((ch) => {
                    const taskPoints = (ch.attachments ?? []).filter((a) => a.task_point_id !== '');
                    return (
                      <div
                        key={ch.id}
                        style={{
                          padding: ch.is_group ? '8px 4px 2px' : '12px 14px',
                          borderRadius: 10,
                          border: ch.is_group ? 'none' : '1px solid var(--border)',
                          background: ch.is_group ? 'transparent' : 'var(--surface-subtle)',
                        }}
                      >
                        <div className="row-between">
                          <div style={{ fontWeight: ch.is_group ? 700 : 600 }}>
                            {ch.number ? `${ch.number} ` : ''}
                            {ch.title}
                          </div>
                          {ch.closed && (
                            <span className="badge badge-neutral">
                              <Lock size={11} /> 已关闭
                            </span>
                          )}
                        </div>
                        {!ch.is_group && taskPoints.length > 0 && (
                          <div className="stack" style={{ marginTop: 8, gap: 6 }}>
                            {taskPoints.map((att) => (
                              <div key={att.id} className="row-between" style={{ fontSize: 13 }}>
                                <div className="row" style={{ gap: 6, minWidth: 0 }}>
                                  <span className="badge badge-neutral">{kindLabel(att.kind)}</span>
                                  <span className="truncate">{att.title || '未命名任务点'}</span>
                                </div>
                                {att.platform_closed ? (
                                  <span className="badge badge-neutral">平台已关闭</span>
                                ) : att.passed_known && att.passed ? (
                                  <span className="badge badge-green">
                                    <CheckCircle2 size={11} /> 已完成
                                  </span>
                                ) : (
                                  <span className="badge badge-amber">待完成</span>
                                )}
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

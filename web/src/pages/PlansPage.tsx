import React, { useEffect, useMemo, useState } from 'react';
import {
  Archive,
  ChevronLeft,
  ChevronRight,
  Pause,
  Play,
  Plus,
  RotateCw,
  Search,
  SlidersHorizontal,
  Sparkles,
  X,
} from 'lucide-react';
import { Account, Course, Plan, PlanTask, TikuModel, api, kindLabel } from '../api/client';

const TASK_PAGE_SIZE = 50;

interface Props {
  accounts: Account[];
  plans: Plan[];
  models: TikuModel[];
  taskTick: number;
  onRefreshPlans: () => void;
  notify: (msg: string, isError?: boolean) => void;
}

export function PlansPage({ accounts, plans, models, taskTick, onRefreshPlans, notify }: Props) {
  const [selectedPlanId, setSelectedPlanId] = useState('');
  const [statusFilter, setStatusFilter] = useState('');
  const [kindFilter, setKindFilter] = useState('');
  const [search, setSearch] = useState('');
  const [taskPage, setTaskPage] = useState(0);
  const [tasks, setTasks] = useState<PlanTask[]>([]);
  const [totalTasks, setTotalTasks] = useState(0);
  const [loadingTasks, setLoadingTasks] = useState(false);

  // 修改测验配置弹窗
  const [quizEditPlan, setQuizEditPlan] = useState<Plan | null>(null);
  const [editQuizEnabled, setEditQuizEnabled] = useState(false);
  const [editQuizModelId, setEditQuizModelId] = useState('');
  const [editQuizMode, setEditQuizMode] = useState<'cache_first' | 'always_llm'>('cache_first');
  const [savingQuizEdit, setSavingQuizEdit] = useState(false);

  // 新建计划弹窗状态
  const [createOpen, setCreateOpen] = useState(false);
  const [planAccountId, setPlanAccountId] = useState('');
  const [planName, setPlanName] = useState('');
  const [accountCourses, setAccountCourses] = useState<Course[]>([]);
  const [courseSearch, setCourseSearch] = useState('');
  const [selectedCourseIds, setSelectedCourseIds] = useState<string[]>([]);
  const [selectedKinds, setSelectedKinds] = useState<string[]>(['video', 'audio', 'document']);
  const [quizEnabled, setQuizEnabled] = useState(false);
  const [quizModelId, setQuizModelId] = useState('');
  const [quizMode, setQuizMode] = useState<'cache_first' | 'always_llm'>('cache_first');
  const [creating, setCreating] = useState(false);

  useEffect(() => {
    if (!selectedPlanId && plans.length > 0) {
      setSelectedPlanId(plans[0].id);
    } else if (selectedPlanId && !plans.some((p) => p.id === selectedPlanId)) {
      setSelectedPlanId(plans[0]?.id ?? '');
    }
  }, [plans, selectedPlanId]);

  useEffect(() => {
    setTaskPage(0);
  }, [selectedPlanId, statusFilter, kindFilter, search]);

  useEffect(() => {
    if (!selectedPlanId) {
      setTasks([]);
      setTotalTasks(0);
      return;
    }
    let cancelled = false;
    setLoadingTasks(true);
    api
      .listTasks({
        plan_id: selectedPlanId,
        status: statusFilter,
        kind: kindFilter,
        search,
        limit: TASK_PAGE_SIZE,
        offset: taskPage * TASK_PAGE_SIZE,
      })
      .then((res) => {
        if (!cancelled) {
          setTasks(res.tasks);
          setTotalTasks(res.total_count);
        }
      })
      .catch(() => {})
      .finally(() => {
        if (!cancelled) setLoadingTasks(false);
      });
    return () => {
      cancelled = true;
    };
  }, [selectedPlanId, statusFilter, kindFilter, search, taskPage, taskTick]);

  useEffect(() => {
    if (!createOpen) return;
    const targetAcc = planAccountId || accounts[0]?.id || '';
    setPlanAccountId(targetAcc);
    if (!quizModelId && models.length > 0) {
      const enabled = models.find((m) => !m.disabled);
      if (enabled) setQuizModelId(enabled.id);
    }
  }, [createOpen, accounts, models]);

  useEffect(() => {
    if (!createOpen || !planAccountId) {
      setAccountCourses([]);
      return;
    }
    api
      .listAccountCourses(planAccountId)
      .then((res) => {
        setAccountCourses(res.courses);
        setSelectedCourseIds([]);
      })
      .catch(() => setAccountCourses([]));
  }, [createOpen, planAccountId]);

  const filteredCourses = useMemo(() => {
    const q = courseSearch.trim().toLowerCase();
    return accountCourses.filter((c) => {
      if (c.platform_state === 'closed') return false;
      if (!q) return true;
      return c.title.toLowerCase().includes(q) || c.teacher.toLowerCase().includes(q);
    });
  }, [accountCourses, courseSearch]);

  const toggleCourse = (id: string) => {
    setSelectedCourseIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const toggleKind = (kind: string) => {
    setSelectedKinds((prev) => (prev.includes(kind) ? prev.filter((x) => x !== kind) : [...prev, kind]));
  };

  const handleCreatePlan = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!planAccountId) {
      notify('请先选择托管账号', true);
      return;
    }
    if (selectedCourseIds.length === 0) {
      notify('请至少选择一门进行中的课程', true);
      return;
    }
    const kinds = [...selectedKinds];
    if (quizEnabled && !kinds.includes('quiz')) kinds.push('quiz');
    if (kinds.length === 0) {
      notify('请至少选择一种任务类型', true);
      return;
    }
    setCreating(true);
    try {
      const res = await api.createPlan({
        account_id: planAccountId,
        name: planName.trim(),
        scope: { course_ids: selectedCourseIds, task_kinds: kinds },
        quiz_enabled: quizEnabled,
        quiz_model_id: quizEnabled ? quizModelId : '',
        quiz_mode: quizMode,
        auto_start: true,
      });
      notify(
        res.plan.status === 'completed'
          ? `计划「${res.plan.name}」内任务已全部确认完成`
          : `计划「${res.plan.name}」已创建并开始执行`,
      );
      setCreateOpen(false);
      setPlanName('');
      setSelectedPlanId(res.plan.id);
      onRefreshPlans();
    } catch (err) {
      notify(err instanceof Error ? err.message : '创建计划失败', true);
    } finally {
      setCreating(false);
    }
  };

  const handleTogglePlan = async (plan: Plan) => {
    try {
      if (plan.status === 'running') {
        await api.pausePlan(plan.id);
        notify(`已暂停计划「${plan.name}」`);
      } else {
        await api.resumePlan(plan.id);
        notify(`已恢复计划「${plan.name}」`);
      }
      onRefreshPlans();
    } catch (err) {
      notify(err instanceof Error ? err.message : '操作失败', true);
    }
  };

  const handleArchivePlan = async (plan: Plan) => {
    if (!window.confirm(`确定归档计划「${plan.name}」吗？在途任务将立即停止。`)) return;
    try {
      await api.archivePlan(plan.id);
      notify(`已归档计划「${plan.name}」`);
      onRefreshPlans();
    } catch (err) {
      notify(err instanceof Error ? err.message : '归档失败', true);
    }
  };

  const handleReschedule = async (task: PlanTask, recheckAnswer = false) => {
    try {
      await api.rescheduleTask(task.id, recheckAnswer);
      notify(recheckAnswer ? '已触发重新查题并重新调度' : '任务已加入重新调度队列');
      onRefreshPlans();
    } catch (err) {
      notify(err instanceof Error ? err.message : '重新调度失败', true);
    }
  };

  const openQuizEdit = (plan: Plan) => {
    setQuizEditPlan(plan);
    setEditQuizEnabled(plan.quiz_enabled);
    setEditQuizModelId(plan.quiz_model_id || '');
    setEditQuizMode(plan.quiz_mode === 'always_llm' ? 'always_llm' : 'cache_first');
  };

  const handleSaveQuizEdit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!quizEditPlan) return;
    setSavingQuizEdit(true);
    try {
      await api.updatePlanQuiz(quizEditPlan.id, {
        quiz_enabled: editQuizEnabled,
        quiz_model_id: editQuizEnabled ? editQuizModelId : '',
        quiz_mode: editQuizMode,
      });
      notify(`已更新「${quizEditPlan.name}」的测验作答策略`);
      setQuizEditPlan(null);
      onRefreshPlans();
    } catch (err) {
      notify(err instanceof Error ? err.message : '更新测验配置失败', true);
    } finally {
      setSavingQuizEdit(false);
    }
  };

  const selectedPlan = plans.find((p) => p.id === selectedPlanId);
  const totalPages = Math.max(1, Math.ceil(totalTasks / TASK_PAGE_SIZE));

  const statusText = (s: string) => {
    switch (s) {
      case 'running':
        return '执行中';
      case 'verifying':
        return '核验中';
      case 'pending':
        return '待执行';
      case 'confirmed':
        return '已确认完成';
      case 'attention':
        return '需关注';
      case 'closed':
        return '平台已关闭';
      case 'unsupported':
        return '暂不支持';
      default:
        return s;
    }
  };

  return (
    <div className="stack" style={{ gap: 20 }}>
      <div className="card">
        <div className="card-header">
          <div>
            <h2 className="card-title">学习计划</h2>
            <p className="card-subtitle">支持多账号并行调度，按任务点细粒度并发执行并独立核验</p>
          </div>
          <button
            type="button"
            className="btn btn-primary"
            disabled={accounts.length === 0}
            onClick={() => setCreateOpen(true)}
          >
            <Plus size={15} /> 新建计划
          </button>
        </div>

        {plans.length === 0 ? (
          <div className="empty-state">
            <div>还没有任何学习计划</div>
            <button
              type="button"
              className="btn btn-primary btn-sm"
              disabled={accounts.length === 0}
              onClick={() => setCreateOpen(true)}
            >
              <Plus size={14} /> 创建首个计划
            </button>
          </div>
        ) : (
          <div className="cards-grid">
            {plans.map((p) => {
              const selected = p.id === selectedPlanId;
              const pct = p.progress.total > 0 ? Math.round((p.progress.confirmed / p.progress.total) * 100) : 0;
              return (
                <div
                  key={p.id}
                  onClick={() => setSelectedPlanId(p.id)}
                  style={{
                    border: `1.5px solid ${selected ? 'var(--accent)' : 'var(--border)'}`,
                    background: selected ? 'var(--accent-soft)' : 'var(--surface)',
                    borderRadius: 12,
                    padding: 15,
                    cursor: 'pointer',
                    display: 'flex',
                    flexDirection: 'column',
                    gap: 10,
                  }}
                >
                  <div className="row-between">
                    <div style={{ fontWeight: 650 }} className="truncate">
                      {p.name}
                    </div>
                    <span
                      className={`badge ${
                        p.status === 'running'
                          ? 'badge-blue'
                          : p.status === 'completed'
                            ? 'badge-green'
                            : 'badge-amber'
                      }`}
                    >
                      {p.status === 'running' ? '运行中' : p.status === 'completed' ? '已完成' : '已暂停'}
                    </span>
                  </div>
                  <div className="muted">
                    {p.account_name || '托管账号'} · {p.progress.confirmed}/{p.progress.total} ({pct}%)
                    {p.quiz_enabled ? ` · 自动做题 (${p.quiz_model_id || '默认模型'})` : ''}
                  </div>
                  <div className="progress-track">
                    <div className="progress-fill green" style={{ width: `${pct}%` }} />
                  </div>
                  <div className="row-between" onClick={(e) => e.stopPropagation()}>
                    <div className="row" style={{ gap: 6 }}>
                      {p.status !== 'completed' && (
                        <button type="button" className="btn btn-sm" onClick={() => handleTogglePlan(p)}>
                          {p.status === 'running' ? <Pause size={13} /> : <Play size={13} />}
                          {p.status === 'running' ? '暂停' : '恢复'}
                        </button>
                      )}
                      <button type="button" className="btn btn-sm" onClick={() => openQuizEdit(p)}>
                        <SlidersHorizontal size={13} /> 测验策略
                      </button>
                    </div>
                    <button type="button" className="btn btn-sm btn-ghost" onClick={() => handleArchivePlan(p)}>
                      <Archive size={13} /> 归档
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {selectedPlan && (
        <div className="card">
          <div className="card-header">
            <div>
              <h2 className="card-title">{selectedPlan.name} · 任务队列</h2>
              <p className="card-subtitle">
                共 {totalTasks} 条匹配任务 · 已确认 {selectedPlan.progress.confirmed} · 运行中{' '}
                {selectedPlan.progress.running + selectedPlan.progress.verifying} · 需关注{' '}
                {selectedPlan.progress.attention}
                {selectedPlan.progress.closed > 0 ? ` · 平台关闭 ${selectedPlan.progress.closed}` : ''}
              </p>
            </div>
            <div className="row">
              <div style={{ position: 'relative' }}>
                <Search
                  size={14}
                  style={{ position: 'absolute', left: 10, top: '50%', transform: 'translateY(-50%)', color: 'var(--muted)' }}
                />
                <input
                  className="input"
                  style={{ paddingLeft: 30, width: 190, height: 34 }}
                  placeholder="搜索任务或章节…"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                />
              </div>
              <select
                className="select"
                style={{ width: 120, height: 34 }}
                value={statusFilter}
                onChange={(e) => setStatusFilter(e.target.value)}
              >
                <option value="">全部状态</option>
                <option value="active">执行/核验中</option>
                <option value="pending">待执行</option>
                <option value="confirmed">已确认完成</option>
                <option value="attention">需关注</option>
                <option value="closed">平台已关闭</option>
                <option value="unsupported">暂不支持</option>
              </select>
              <select
                className="select"
                style={{ width: 110, height: 34 }}
                value={kindFilter}
                onChange={(e) => setKindFilter(e.target.value)}
              >
                <option value="">全部类型</option>
                <option value="video">视频</option>
                <option value="audio">音频</option>
                <option value="document">文档</option>
                <option value="quiz">测验</option>
              </select>
            </div>
          </div>

          <div className="table-wrap">
            <table className="table">
              <thead>
                <tr>
                  <th>任务点</th>
                  <th>类型</th>
                  <th style={{ minWidth: 200 }}>执行观察与进度</th>
                  <th>状态说明</th>
                  <th style={{ textAlign: 'right' }}>操作</th>
                </tr>
              </thead>
              <tbody>
                {loadingTasks && tasks.length === 0 ? (
                  <tr>
                    <td colSpan={5} style={{ textAlign: 'center', padding: 32 }} className="muted">
                      正在加载任务…
                    </td>
                  </tr>
                ) : tasks.length === 0 ? (
                  <tr>
                    <td colSpan={5} style={{ textAlign: 'center', padding: 32 }} className="muted">
                      当前筛选条件下没有任务
                    </td>
                  </tr>
                ) : (
                  tasks.map((t) => {
                    const isRunning = t.status === 'running' || t.status === 'verifying';
                    const hasObs = t.observation_fraction !== undefined && t.observation_fraction !== null;
                    const pct = t.status === 'confirmed' ? 100 : hasObs ? Math.round((t.observation_fraction ?? 0) * 100) : 0;
                    const canReschedule = !isRunning && t.status !== 'confirmed' && t.status !== 'unsupported';
                    return (
                      <tr key={t.id}>
                        <td style={{ maxWidth: 320 }}>
                          <div style={{ fontWeight: 550 }} className="truncate" title={t.title}>
                            {t.title}
                          </div>
                          <div className="muted truncate" title={`${t.course_title} / ${t.chapter_title}`}>
                            {t.course_title} · {t.chapter_title}
                          </div>
                        </td>
                        <td>
                          <span className="badge badge-neutral">{kindLabel(t.kind)}</span>
                        </td>
                        <td>
                          <div className="stack" style={{ gap: 5 }}>
                            <div className="progress-track">
                              {isRunning && !hasObs ? (
                                <div className="progress-indeterminate" />
                              ) : (
                                <div
                                  className={`progress-fill ${t.status === 'confirmed' ? 'green' : ''}`}
                                  style={{ width: `${pct}%` }}
                                />
                              )}
                            </div>
                            <div className="muted truncate" style={{ maxWidth: 240 }}>
                              {t.observation_note || (hasObs ? `${pct}%` : statusText(t.status))}
                            </div>
                          </div>
                        </td>
                        <td style={{ maxWidth: 260 }}>
                          <div style={{ fontSize: 13 }}>{statusText(t.status)}</div>
                          {t.last_error_detail && (
                            <div style={{ fontSize: 12, color: 'var(--red)' }}>{t.last_error_detail}</div>
                          )}
                        </td>
                        <td style={{ textAlign: 'right' }}>
                          {canReschedule && (
                            <div className="row" style={{ justifyContent: 'flex-end', gap: 6 }}>
                              <button
                                type="button"
                                className="btn btn-sm"
                                onClick={() => handleReschedule(t, false)}
                              >
                                <RotateCw size={12} />
                                {t.status === 'closed' ? '重新检查可用性' : '重新调度'}
                              </button>
                              {t.kind === 'quiz' && t.status === 'attention' && (
                                <button
                                  type="button"
                                  className="btn btn-sm btn-primary"
                                  onClick={() => handleReschedule(t, true)}
                                >
                                  <Sparkles size={12} /> 重查答案
                                </button>
                              )}
                            </div>
                          )}
                        </td>
                      </tr>
                    );
                  })
                )}
              </tbody>
            </table>
          </div>

          {totalPages > 1 && (
            <div className="row-between" style={{ marginTop: 14, paddingTop: 12, borderTop: '1px solid var(--border)' }}>
              <span className="muted">
                第 {taskPage + 1} / {totalPages} 页 · 共 {totalTasks} 条任务
              </span>
              <div className="row" style={{ gap: 6 }}>
                <button
                  type="button"
                  className="btn btn-sm"
                  disabled={taskPage === 0}
                  onClick={() => setTaskPage((p) => Math.max(0, p - 1))}
                >
                  <ChevronLeft size={14} /> 上一页
                </button>
                <button
                  type="button"
                  className="btn btn-sm"
                  disabled={taskPage + 1 >= totalPages}
                  onClick={() => setTaskPage((p) => Math.min(totalPages - 1, p + 1))}
                >
                  下一页 <ChevronRight size={14} />
                </button>
              </div>
            </div>
          )}
        </div>
      )}

      {quizEditPlan && (
        <div className="modal-backdrop" onClick={() => setQuizEditPlan(null)}>
          <div className="modal" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3 className="card-title">调整测验作答策略 · {quizEditPlan.name}</h3>
              <button type="button" className="btn btn-ghost btn-icon" onClick={() => setQuizEditPlan(null)}>
                <X size={16} />
              </button>
            </div>
            <form onSubmit={handleSaveQuizEdit}>
              <div className="modal-body">
                <label className="checkbox-row">
                  <input
                    type="checkbox"
                    checked={editQuizEnabled}
                    onChange={(e) => setEditQuizEnabled(e.target.checked)}
                  />
                  <span>启用章节测验自动答题并提交</span>
                </label>

                {editQuizEnabled && (
                  <div className="stack">
                    <div className="field">
                      <label>答题模型</label>
                      <select
                        className="select"
                        value={editQuizModelId}
                        onChange={(e) => setEditQuizModelId(e.target.value)}
                      >
                        <option value="">跟随题库默认模型</option>
                        {models
                          .filter((m) => !m.disabled)
                          .map((m) => (
                            <option key={m.id} value={m.id}>
                              {m.display_name} ({m.model})
                            </option>
                          ))}
                      </select>
                    </div>
                    <div className="field">
                      <label>作答缓存策略</label>
                      <select
                        className="select"
                        value={editQuizMode}
                        onChange={(e) => setEditQuizMode(e.target.value as 'cache_first' | 'always_llm')}
                      >
                        <option value="cache_first">优先命中精确缓存（推荐）</option>
                        <option value="always_llm">跳过缓存，始终调用模型</option>
                      </select>
                    </div>
                  </div>
                )}
              </div>
              <div className="modal-footer">
                <button type="button" className="btn" onClick={() => setQuizEditPlan(null)}>
                  取消
                </button>
                <button type="submit" className="btn btn-primary" disabled={savingQuizEdit}>
                  {savingQuizEdit ? '保存中…' : '保存并即时生效'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}

      {createOpen && (
        <div className="modal-backdrop" onClick={() => setCreateOpen(false)}>
          <div className="modal modal-lg" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3 className="card-title">新建学习计划</h3>
              <button type="button" className="btn btn-ghost btn-icon" onClick={() => setCreateOpen(false)}>
                <X size={16} />
              </button>
            </div>
            <form onSubmit={handleCreatePlan}>
              <div className="modal-body">
                <div className="form-grid">
                  <div className="field">
                    <label>托管账号</label>
                    <select
                      className="select"
                      value={planAccountId}
                      onChange={(e) => setPlanAccountId(e.target.value)}
                    >
                      {accounts.map((a) => (
                        <option key={a.id} value={a.id}>
                          {a.display_name} ({a.account_hint})
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="field">
                    <label>计划名称（选填）</label>
                    <input
                      className="input"
                      placeholder="留空将按所选课程自动命名"
                      value={planName}
                      onChange={(e) => setPlanName(e.target.value)}
                    />
                  </div>
                </div>

                <div className="field">
                  <div className="row-between">
                    <label>选择进行中的课程（已选 {selectedCourseIds.length} 门）</label>
                    <div className="row" style={{ gap: 6 }}>
                      <button
                        type="button"
                        className="btn btn-sm btn-ghost"
                        onClick={() => setSelectedCourseIds(filteredCourses.map((c) => c.id))}
                      >
                        全选
                      </button>
                      <button
                        type="button"
                        className="btn btn-sm btn-ghost"
                        onClick={() => setSelectedCourseIds([])}
                      >
                        清空
                      </button>
                    </div>
                  </div>
                  <input
                    className="input"
                    placeholder="按课程名或教师模糊筛选…"
                    value={courseSearch}
                    onChange={(e) => setCourseSearch(e.target.value)}
                  />
                  <div
                    style={{
                      maxHeight: 200,
                      overflowY: 'auto',
                      border: '1px solid var(--border)',
                      borderRadius: 8,
                      padding: 8,
                      display: 'flex',
                      flexDirection: 'column',
                      gap: 4,
                    }}
                  >
                    {filteredCourses.length === 0 ? (
                      <div className="muted" style={{ padding: 12, textAlign: 'center' }}>
                        没有可选的进行中课程（请先在账号页同步课程）
                      </div>
                    ) : (
                      filteredCourses.map((c) => (
                        <label
                          key={c.id}
                          className="checkbox-row"
                          style={{
                            padding: '6px 8px',
                            borderRadius: 6,
                            background: selectedCourseIds.includes(c.id) ? 'var(--accent-soft)' : 'transparent',
                          }}
                        >
                          <input
                            type="checkbox"
                            checked={selectedCourseIds.includes(c.id)}
                            onChange={() => toggleCourse(c.id)}
                          />
                          <span style={{ flex: 1 }} className="truncate">
                            {c.title}
                          </span>
                          <span className="muted">
                            {c.completed_tasks}/{c.total_tasks}
                          </span>
                        </label>
                      ))
                    )}
                  </div>
                </div>

                <div className="field">
                  <label>包含的任务类型</label>
                  <div className="row" style={{ gap: 16 }}>
                    {(['video', 'audio', 'document'] as const).map((k) => (
                      <label key={k} className="checkbox-row">
                        <input
                          type="checkbox"
                          checked={selectedKinds.includes(k)}
                          onChange={() => toggleKind(k)}
                        />
                        <span>{kindLabel(k)}</span>
                      </label>
                    ))}
                    <label className="checkbox-row">
                      <input
                        type="checkbox"
                        checked={quizEnabled}
                        onChange={(e) => setQuizEnabled(e.target.checked)}
                      />
                      <span>章节测验（自动答题并提交）</span>
                    </label>
                  </div>
                </div>

                {quizEnabled && (
                  <div
                    className="form-grid"
                    style={{
                      padding: 14,
                      borderRadius: 10,
                      background: 'var(--surface-subtle)',
                      border: '1px solid var(--border)',
                    }}
                  >
                    <div className="field">
                      <label>答题模型</label>
                      <select
                        className="select"
                        value={quizModelId}
                        onChange={(e) => setQuizModelId(e.target.value)}
                      >
                        <option value="">跟随题库默认模型</option>
                        {models
                          .filter((m) => !m.disabled)
                          .map((m) => (
                            <option key={m.id} value={m.id}>
                              {m.display_name} ({m.model})
                            </option>
                          ))}
                      </select>
                    </div>
                    <div className="field">
                      <label>作答缓存策略</label>
                      <select
                        className="select"
                        value={quizMode}
                        onChange={(e) => setQuizMode(e.target.value as 'cache_first' | 'always_llm')}
                      >
                        <option value="cache_first">优先命中精确缓存（推荐）</option>
                        <option value="always_llm">跳过缓存，始终调用模型</option>
                      </select>
                    </div>
                  </div>
                )}
              </div>
              <div className="modal-footer">
                <button type="button" className="btn" onClick={() => setCreateOpen(false)}>
                  取消
                </button>
                <button type="submit" className="btn btn-primary" disabled={creating}>
                  {creating ? '正在生成任务队列…' : '创建并开始托管'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}

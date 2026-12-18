export interface AuthStatus {
  initialized: boolean;
  authenticated: boolean;
  version: string;
}

export interface DashboardStats {
  accounts_total: number;
  accounts_active: number;
  courses_total: number;
  plans_running: number;
  tasks_pending: number;
  tasks_running: number;
  tasks_confirmed: number;
  tasks_attention: number;
  tasks_closed: number;
  tiku_queries: number;
  tiku_cache_hits: number;
  tiku_total_tokens: number;
}

export interface RuntimeMetrics {
  active_tasks: number;
  global_concurrency: number;
  per_account_concurrency: number;
  active_by_account: Record<string, number>;
  current_interval_ms: number;
  upstream_request_count: number;
  upstream_throttles: number;
  sse_subscribers: number;
}

export interface RuntimeSettings {
  global_concurrency: number;
  per_account_concurrency: number;
  chapter_concurrency: number;
  request_interval_ms: number;
  request_interval_floor_ms: number;
  tiku_concurrency: number;
  tiku_default_model_id: string;
  tiku_caption_model_id: string;
  tiku_audio_model_id: string;
  tiku_cache_ttl_days: number;
}

export interface Account {
  id: string;
  subject: string;
  display_name: string;
  school: string;
  account_hint: string;
  session_expires_at: string;
  status: string;
  last_error: string;
  sync_status: string;
  sync_message: string;
  last_sync_at?: string;
  course_count?: number;
  pending_tasks?: number;
  running_tasks?: number;
  completed_tasks?: number;
}

export interface Course {
  id: string;
  account_id: string;
  external_course_id: string;
  external_class_id: string;
  title: string;
  teacher: string;
  term: string;
  platform_state: string;
  has_cover: boolean;
  total_tasks: number;
  completed_tasks: number;
  synced_at?: string;
}

export interface Attachment {
  id: string;
  chapter_external_id: string;
  object_id: string;
  task_point_id: string;
  kind: string;
  title: string;
  duration_seconds: number;
  played_seconds: number;
  passed: boolean;
  passed_known: boolean;
  platform_closed: boolean;
}

export interface Chapter {
  id: string;
  external_id: string;
  parent_external_id: string;
  number: string;
  is_group: boolean;
  closed: boolean;
  title: string;
  sort_order: number;
  attachments?: Attachment[];
}

export interface PlanProgress {
  total: number;
  confirmed: number;
  running: number;
  verifying: number;
  pending: number;
  attention: number;
  closed: number;
  unsupported: number;
}

export interface Plan {
  id: string;
  account_id: string;
  account_name?: string;
  name: string;
  status: string;
  scope: {
    course_ids: string[];
    chapter_ids?: string[];
    task_kinds?: string[];
  };
  quiz_enabled: boolean;
  quiz_model_id: string;
  quiz_mode: string;
  progress: PlanProgress;
  created_at: string;
  updated_at: string;
}

export interface PlanTask {
  id: string;
  plan_id: string;
  account_id: string;
  course_title: string;
  chapter_title: string;
  kind: string;
  title: string;
  duration_seconds: number;
  status: string;
  observation_fraction?: number;
  observation_position?: number;
  observation_note?: string;
  observation_at?: string;
  platform_check_status?: string;
  platform_check_note?: string;
  platform_checked_at?: string;
  attempts: number;
  answer_retry_gen: number;
  next_retry_at?: string;
  last_error_code?: string;
  last_error_class?: string;
  last_error_detail?: string;
}

export interface TikuModel {
  id: string;
  display_name: string;
  protocol: string;
  vendor: string;
  base_url: string;
  model: string;
  has_api_key: boolean;
  vision: boolean;
  audio: boolean;
  tool_call: boolean;
  reasoning: boolean;
  context: number;
  max_output_tokens: number;
  disabled: boolean;
}

export interface DiscoveredModel {
  id: string;
  display_name?: string;
  owned_by?: string;
  context?: number;
  capabilities?: string[];
  metadata_matched?: boolean;
}

export interface TikuQueryResult {
  request_id: string;
  status: string;
  question: string;
  answer?: string;
  mode: string;
  cache: { hit: boolean; entry_id?: string | null };
  usage: {
    input_tokens?: number | null;
    output_tokens?: number | null;
    total_tokens?: number | null;
    complete: boolean;
  };
  latency_ms: number;
}

export interface TikuQueryRow {
  request_id: string;
  offering_id: string;
  mode: string;
  status: string;
  answer: string;
  cache_hit: boolean;
  latency_ms: number;
  created_at: string;
}

export interface TikuCacheEntry {
  id: string;
  offering_id: string;
  question_title: string;
  question_options: string;
  question_type: string;
  answer: string;
  expires_at: string;
  invalidated_at?: string;
  invalidation_reason?: string;
  created_at: string;
}

export class ApiError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  });
  const text = await res.text();
  let data: Record<string, unknown> = {};
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = {};
    }
  }
  if (!res.ok) {
    const errObj = data.error as { code?: string; message?: string } | undefined;
    throw new ApiError(res.status, errObj?.code ?? 'request_failed', errObj?.message ?? `请求失败 (${res.status})`);
  }
  return data as T;
}

export const api = {
  authStatus: () => request<AuthStatus>('/api/v1/auth/status'),
  setupPassword: (password: string) =>
    request<{ ok: boolean }>('/api/v1/auth/setup', { method: 'POST', body: JSON.stringify({ password }) }),
  login: (password: string) =>
    request<{ ok: boolean }>('/api/v1/auth/login', { method: 'POST', body: JSON.stringify({ password }) }),
  logout: () => request<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),
  changePassword: (current_password: string, new_password: string) =>
    request<{ ok: boolean }>('/api/v1/auth/password', {
      method: 'POST',
      body: JSON.stringify({ current_password, new_password }),
    }),

  dashboard: () =>
    request<{ stats: DashboardStats; metrics: RuntimeMetrics; settings: RuntimeSettings; version: string }>(
      '/api/v1/dashboard',
    ),

  listAccounts: () => request<{ accounts: Account[] }>('/api/v1/accounts'),
  addAccount: (payload: { school: string; account: string; password: string; auto_sync: boolean }) =>
    request<{ account: Account }>('/api/v1/accounts', { method: 'POST', body: JSON.stringify(payload) }),
  deleteAccount: (id: string) => request<{ ok: boolean }>(`/api/v1/accounts/${id}`, { method: 'DELETE' }),
  syncAccount: (id: string) => request<{ ok: boolean; message: string }>(`/api/v1/accounts/${id}/sync`, { method: 'POST' }),
  listAccountCourses: (id: string) => request<{ courses: Course[] }>(`/api/v1/accounts/${id}/courses`),
  listCourseChapters: (id: string) => request<{ course: Course; chapters: Chapter[] }>(`/api/v1/courses/${id}/chapters`),

  listPlans: (accountId?: string) =>
    request<{ plans: Plan[] }>(`/api/v1/plans${accountId ? `?account_id=${encodeURIComponent(accountId)}` : ''}`),
  createPlan: (payload: {
    account_id: string;
    name: string;
    scope: { course_ids: string[]; task_kinds?: string[] };
    quiz_enabled: boolean;
    quiz_model_id: string;
    quiz_mode: string;
    auto_start: boolean;
  }) => request<{ plan: Plan }>('/api/v1/plans', { method: 'POST', body: JSON.stringify(payload) }),
  pausePlan: (id: string) => request<{ plan: Plan }>(`/api/v1/plans/${id}/pause`, { method: 'POST' }),
  resumePlan: (id: string) => request<{ plan: Plan }>(`/api/v1/plans/${id}/resume`, { method: 'POST' }),
  updatePlanQuiz: (id: string, payload: { quiz_enabled: boolean; quiz_model_id: string; quiz_mode: string }) =>
    request<{ plan: Plan }>(`/api/v1/plans/${id}/quiz`, { method: 'PATCH', body: JSON.stringify(payload) }),
  archivePlan: (id: string) => request<{ ok: boolean }>(`/api/v1/plans/${id}`, { method: 'DELETE' }),

  listTasks: (params: Record<string, string | number | undefined>) => {
    const sp = new URLSearchParams();
    Object.entries(params).forEach(([k, v]) => {
      if (v !== undefined && v !== '') sp.set(k, String(v));
    });
    return request<{ tasks: PlanTask[]; total_count: number }>(`/api/v1/tasks?${sp.toString()}`);
  },
  rescheduleTask: (id: string, recheck_answer = false) =>
    request<{ task: PlanTask }>(`/api/v1/tasks/${id}/reschedule`, {
      method: 'POST',
      body: JSON.stringify({ recheck_answer }),
    }),

  listTikuModels: () =>
    request<{ models: TikuModel[]; slots: Record<string, string>; protocols: string[] }>('/api/v1/tiku/models'),
  saveTikuModel: (payload: Record<string, unknown>) =>
    request<{ model: TikuModel }>('/api/v1/tiku/models', { method: 'POST', body: JSON.stringify(payload) }),
  deleteTikuModel: (id: string) => request<{ ok: boolean }>(`/api/v1/tiku/models/${id}`, { method: 'DELETE' }),
  toggleTikuModel: (id: string, disabled: boolean) =>
    request<{ ok: boolean }>(`/api/v1/tiku/models/${id}/disabled`, {
      method: 'PATCH',
      body: JSON.stringify({ disabled }),
    }),
  updateTikuSlots: (payload: { default_model_id: string; caption_model_id: string; audio_model_id: string }) =>
    request<{ ok: boolean }>('/api/v1/tiku/slots', { method: 'PUT', body: JSON.stringify(payload) }),
  discoverTikuModels: (payload: {
    protocol: string;
    base_url: string;
    api_key: string;
    vendor: string;
    existing_model_id?: string;
  }) => request<{ models: DiscoveredModel[] }>('/api/v1/tiku/discover', { method: 'POST', body: JSON.stringify(payload) }),
  checkTikuReachability: (payload: { protocol: string; base_url: string; api_key: string; existing_model_id?: string }) =>
    request<{ reachable: boolean }>('/api/v1/tiku/reachability', { method: 'POST', body: JSON.stringify(payload) }),
  testTikuModel: (id: string, kind: 'connectivity' | 'functional', confirm_cost = false) =>
    request<{ result: { status: string; reachable: boolean; functional: boolean; latency_ms: number; error_code?: string } }>(
      `/api/v1/tiku/models/${id}/test`,
      { method: 'POST', body: JSON.stringify({ kind, confirm_cost }) },
    ),
  queryTiku: (payload: {
    model_id: string;
    mode: string;
    title: string;
    options: string;
    type: string;
    images?: string[];
  }) => request<{ result: TikuQueryResult }>('/api/v1/tiku/query', { method: 'POST', body: JSON.stringify(payload) }),
  listTikuQueries: (limit = 30, offset = 0) =>
    request<{ queries: TikuQueryRow[]; total_count: number }>(`/api/v1/tiku/queries?limit=${limit}&offset=${offset}`),
  listTikuCache: (search = '', limit = 30, offset = 0, includeInvalidated = false) =>
    request<{ entries: TikuCacheEntry[]; total_count: number }>(
      `/api/v1/tiku/cache?search=${encodeURIComponent(search)}&include_invalidated=${includeInvalidated ? 'true' : 'false'}&limit=${limit}&offset=${offset}`,
    ),
  invalidateTikuCache: (id: string) =>
    request<{ ok: boolean }>(`/api/v1/tiku/cache/${id}/invalidate`, { method: 'POST', body: JSON.stringify({ reason: 'manual' }) }),

  getRuntimeSettings: () => request<{ settings: RuntimeSettings; metrics: RuntimeMetrics }>('/api/v1/settings/runtime'),
  updateRuntimeSettings: (payload: RuntimeSettings) =>
    request<{ settings: RuntimeSettings; metrics: RuntimeMetrics }>('/api/v1/settings/runtime', {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),
};

export function formatRelativeTime(iso?: string): string {
  if (!iso) return '—';
  const ts = new Date(iso).getTime();
  if (Number.isNaN(ts)) return '—';
  const diff = Math.floor((Date.now() - ts) / 1000);
  if (diff < 10) return '刚刚';
  if (diff < 60) return `${diff} 秒前`;
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  return new Date(iso).toLocaleDateString('zh-CN');
}

export function kindLabel(kind: string): string {
  switch (kind) {
    case 'video':
      return '视频';
    case 'audio':
      return '音频';
    case 'document':
      return '文档';
    case 'quiz':
      return '测验';
    default:
      return '其他';
  }
}

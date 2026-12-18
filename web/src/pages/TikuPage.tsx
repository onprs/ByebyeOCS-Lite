import React, { useEffect, useState } from 'react';
import {
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Cpu,
  Database,
  ImagePlus,
  Play,
  Plus,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
  Wifi,
  X,
} from 'lucide-react';
import {
  DiscoveredModel,
  TikuCacheEntry,
  TikuModel,
  TikuQueryResult,
  TikuQueryRow,
  api,
  formatRelativeTime,
} from '../api/client';

const TIKU_PAGE_SIZE = 30;

interface Props {
  models: TikuModel[];
  slots: Record<string, string>;
  protocols: string[];
  onRefreshModels: () => void;
  notify: (msg: string, isError?: boolean) => void;
}

const protocolLabels: Record<string, string> = {
  'openai-chat': 'OpenAI 兼容',
  'anthropic-messages': 'Anthropic Messages',
  'gemini-generate-content': 'Google Gemini',
  'ollama-chat': 'Ollama 本地模型',
};

export function TikuPage({ models, slots, protocols, onRefreshModels, notify }: Props) {
  const [tab, setTab] = useState<'models' | 'query' | 'cache'>('models');

  // 槽位配置
  const [defaultModelId, setDefaultModelId] = useState('');
  const [captionModelId, setCaptionModelId] = useState('');
  const [audioModelId, setAudioModelId] = useState('');
  const [savingSlots, setSavingSlots] = useState(false);

  // 模型编辑弹窗
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingId, setEditingId] = useState('');
  const [form, setForm] = useState({
    id: '',
    display_name: '',
    protocol: 'openai-chat',
    vendor: '',
    base_url: 'https://api.openai.com/v1',
    model: '',
    api_key: '',
    vision: false,
    audio: false,
    tool_call: false,
    reasoning: false,
    context: 0,
    max_output_tokens: 8192,
  });
  const [discovering, setDiscovering] = useState(false);
  const [discovered, setDiscovered] = useState<DiscoveredModel[]>([]);
  const [savingModel, setSavingModel] = useState(false);

  // 在线查题
  const [queryModelId, setQueryModelId] = useState('');
  const [queryMode, setQueryMode] = useState<'cache_first' | 'always_llm'>('cache_first');
  const [queryType, setQueryType] = useState('single');
  const [queryTitle, setQueryTitle] = useState('');
  const [queryOptions, setQueryOptions] = useState('');
  const [queryImages, setQueryImages] = useState<string[]>([]);
  const [querying, setQuerying] = useState(false);
  const [queryResult, setQueryResult] = useState<TikuQueryResult | null>(null);

  // 缓存与查询历史
  const [cacheSubTab, setCacheSubTab] = useState<'cache' | 'history'>('cache');
  const [cacheSearch, setCacheSearch] = useState('');
  const [includeInvalidated, setIncludeInvalidated] = useState(false);
  const [cachePage, setCachePage] = useState(0);
  const [cacheEntries, setCacheEntries] = useState<TikuCacheEntry[]>([]);
  const [cacheTotal, setCacheTotal] = useState(0);
  const [historyPage, setHistoryPage] = useState(0);
  const [queryHistory, setQueryHistory] = useState<TikuQueryRow[]>([]);
  const [historyTotal, setHistoryTotal] = useState(0);

  useEffect(() => {
    setDefaultModelId(slots.default_model_id ?? '');
    setCaptionModelId(slots.caption_model_id ?? '');
    setAudioModelId(slots.audio_model_id ?? '');
  }, [slots]);

  useEffect(() => {
    setCachePage(0);
  }, [cacheSearch, includeInvalidated]);

  useEffect(() => {
    if (tab !== 'cache') return;
    let cancelled = false;
    if (cacheSubTab === 'cache') {
      api
        .listTikuCache(cacheSearch, TIKU_PAGE_SIZE, cachePage * TIKU_PAGE_SIZE, includeInvalidated)
        .then((res) => {
          if (!cancelled) {
            setCacheEntries(res.entries);
            setCacheTotal(res.total_count);
          }
        })
        .catch(() => {});
    } else {
      api
        .listTikuQueries(TIKU_PAGE_SIZE, historyPage * TIKU_PAGE_SIZE)
        .then((res) => {
          if (!cancelled) {
            setQueryHistory(res.queries);
            setHistoryTotal(res.total_count);
          }
        })
        .catch(() => {});
    }
    return () => {
      cancelled = true;
    };
  }, [tab, cacheSubTab, cacheSearch, includeInvalidated, cachePage, historyPage]);

  const openCreateModal = () => {
    setEditingId('');
    setDiscovered([]);
    setForm({
      id: '',
      display_name: '',
      protocol: protocols[0] || 'openai-chat',
      vendor: '',
      base_url: 'https://api.openai.com/v1',
      model: '',
      api_key: '',
      vision: false,
      audio: false,
      tool_call: false,
      reasoning: false,
      context: 0,
      max_output_tokens: 8192,
    });
    setEditorOpen(true);
  };

  const openEditModal = (m: TikuModel) => {
    setEditingId(m.id);
    setDiscovered([]);
    setForm({
      id: m.id,
      display_name: m.display_name,
      protocol: m.protocol,
      vendor: m.vendor,
      base_url: m.base_url,
      model: m.model,
      api_key: '',
      vision: m.vision,
      audio: m.audio,
      tool_call: m.tool_call,
      reasoning: m.reasoning,
      context: m.context,
      max_output_tokens: m.max_output_tokens || 8192,
    });
    setEditorOpen(true);
  };

  const handleDiscover = async () => {
    setDiscovering(true);
    try {
      const res = await api.discoverTikuModels({
        protocol: form.protocol,
        base_url: form.base_url,
        api_key: form.api_key,
        vendor: form.vendor,
        existing_model_id: editingId || undefined,
      });
      setDiscovered(res.models);
      notify(`已发现 ${res.models.length} 个上游模型`);
    } catch (err) {
      notify(err instanceof Error ? err.message : '拉取上游模型目录失败', true);
    } finally {
      setDiscovering(false);
    }
  };

  const handleReachability = async () => {
    try {
      await api.checkTikuReachability({
        protocol: form.protocol,
        base_url: form.base_url,
        api_key: form.api_key,
        existing_model_id: editingId || undefined,
      });
      notify('上游连接探测正常');
    } catch (err) {
      notify(err instanceof Error ? err.message : '上游连接探测失败', true);
    }
  };

  const applyDiscoveredModel = (item: DiscoveredModel) => {
    const caps = item.capabilities ?? [];
    const safeId = item.id
      .toLowerCase()
      .replace(/[^a-z0-9_-]+/g, '-')
      .replace(/^-+/, '')
      .slice(0, 60);
    setForm((prev) => ({
      ...prev,
      id: prev.id || safeId || 'model-1',
      display_name: item.display_name || item.id,
      model: item.id,
      vision: caps.includes('vision'),
      audio: caps.includes('audio'),
      tool_call: caps.includes('tool_call'),
      reasoning: caps.includes('reasoning'),
      context: item.context || prev.context,
    }));
  };

  const handleSaveModel = async (e: React.FormEvent) => {
    e.preventDefault();
    setSavingModel(true);
    try {
      await api.saveTikuModel(form);
      notify(`模型「${form.display_name || form.id}」已保存并热加载`);
      setEditorOpen(false);
      onRefreshModels();
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存模型失败', true);
    } finally {
      setSavingModel(false);
    }
  };

  const handleSaveSlots = async () => {
    setSavingSlots(true);
    try {
      await api.updateTikuSlots({
        default_model_id: defaultModelId,
        caption_model_id: captionModelId,
        audio_model_id: audioModelId,
      });
      notify('题库槽位已更新并即时生效');
      onRefreshModels();
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存槽位失败', true);
    } finally {
      setSavingSlots(false);
    }
  };

  const handleTestModel = async (m: TikuModel, kind: 'connectivity' | 'functional') => {
    try {
      const res = await api.testTikuModel(m.id, kind, kind === 'functional');
      if (res.result.status === 'passed') {
        notify(`模型「${m.display_name}」${kind === 'connectivity' ? '连通性' : '功能'}测试通过（${res.result.latency_ms} ms）`);
      } else {
        notify(`测试未通过：${res.result.error_code || res.result.status}`, true);
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : '测试模型失败', true);
    }
  };

  const handleAddImages = async (files: FileList | null) => {
    if (!files || files.length === 0) return;
    const remaining = Math.max(0, 4 - queryImages.length);
    const chosen = Array.from(files).slice(0, remaining);
    const readAsDataURL = (file: File) =>
      new Promise<string>((resolve, reject) => {
        const reader = new FileReader();
        reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '');
        reader.onerror = () => reject(new Error('读取图片失败'));
        reader.readAsDataURL(file);
      });
    try {
      const urls = (await Promise.all(chosen.map(readAsDataURL))).filter(Boolean);
      setQueryImages((prev) => [...prev, ...urls].slice(0, 4));
    } catch {
      notify('读取图片文件失败', true);
    }
  };

  const handleQuerySubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!queryTitle.trim()) {
      notify('请输入题干内容', true);
      return;
    }
    setQuerying(true);
    setQueryResult(null);
    try {
      const res = await api.queryTiku({
        model_id: queryModelId,
        mode: queryMode,
        title: queryTitle,
        options: queryOptions,
        type: queryType,
        images: queryImages.length > 0 ? queryImages : undefined,
      });
      setQueryResult(res.result);
    } catch (err) {
      notify(err instanceof Error ? err.message : '查询失败', true);
    } finally {
      setQuerying(false);
    }
  };

  const handleInvalidateCache = async (id: string) => {
    try {
      await api.invalidateTikuCache(id);
      notify('已失效该条答案缓存');
      const res = await api.listTikuCache(cacheSearch, TIKU_PAGE_SIZE, cachePage * TIKU_PAGE_SIZE, includeInvalidated);
      setCacheEntries(res.entries);
      setCacheTotal(res.total_count);
    } catch (err) {
      notify(err instanceof Error ? err.message : '操作失败', true);
    }
  };

  const cacheTotalPages = Math.max(1, Math.ceil(cacheTotal / TIKU_PAGE_SIZE));
  const historyTotalPages = Math.max(1, Math.ceil(historyTotal / TIKU_PAGE_SIZE));

  return (
    <div className="stack" style={{ gap: 20 }}>
      <div className="row-between">
        <div className="tabs">
          <button type="button" className={`tab-btn ${tab === 'models' ? 'active' : ''}`} onClick={() => setTab('models')}>
            模型与槽位
          </button>
          <button type="button" className={`tab-btn ${tab === 'query' ? 'active' : ''}`} onClick={() => setTab('query')}>
            在线查题
          </button>
          <button type="button" className={`tab-btn ${tab === 'cache' ? 'active' : ''}`} onClick={() => setTab('cache')}>
            精确缓存与记录
          </button>
        </div>

        {tab === 'models' && (
          <button type="button" className="btn btn-primary" onClick={openCreateModal}>
            <Plus size={15} /> 添加模型
          </button>
        )}
      </div>

      {tab === 'models' && (
        <>
          <div className="card">
            <div className="card-header">
              <div>
                <h2 className="card-title">默认作答与多模态回退槽位</h2>
                <p className="card-subtitle">主答模型不支持图片或音频时，将自动调用对应槽位完成转述与逐字转写</p>
              </div>
              <button type="button" className="btn btn-primary btn-sm" disabled={savingSlots} onClick={handleSaveSlots}>
                {savingSlots ? '保存中…' : '保存槽位'}
              </button>
            </div>
            <div className="form-grid" style={{ gridTemplateColumns: 'repeat(auto-fit, minmax(220px, 1fr))' }}>
              <div className="field">
                <label>默认主答模型</label>
                <select className="select" value={defaultModelId} onChange={(e) => setDefaultModelId(e.target.value)}>
                  <option value="">自动选用首个可用模型</option>
                  {models.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.display_name} ({m.model})
                    </option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label>图片转述模型（视觉槽位）</label>
                <select className="select" value={captionModelId} onChange={(e) => setCaptionModelId(e.target.value)}>
                  <option value="">未配置</option>
                  {models
                    .filter((m) => m.vision)
                    .map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.display_name} ({m.model})
                      </option>
                    ))}
                </select>
              </div>
              <div className="field">
                <label>音频转写模型（音频槽位）</label>
                <select className="select" value={audioModelId} onChange={(e) => setAudioModelId(e.target.value)}>
                  <option value="">未配置</option>
                  {models
                    .filter((m) => m.audio)
                    .map((m) => (
                      <option key={m.id} value={m.id}>
                        {m.display_name} ({m.model})
                      </option>
                    ))}
                </select>
              </div>
            </div>
          </div>

          <div className="card">
            <div className="card-header">
              <div>
                <h2 className="card-title">已配置的题库模型</h2>
                <p className="card-subtitle">密钥均在本地加密保存，变更后立即热更新</p>
              </div>
            </div>

            {models.length === 0 ? (
              <div className="empty-state">
                <Cpu size={28} />
                <div>尚未配置任何大模型，添加后即可开启全自动章节测验与在线查题</div>
                <button type="button" className="btn btn-primary btn-sm" onClick={openCreateModal}>
                  <Plus size={14} /> 添加首个模型
                </button>
              </div>
            ) : (
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>模型</th>
                      <th>协议与端点</th>
                      <th>能力</th>
                      <th>状态</th>
                      <th style={{ textAlign: 'right' }}>操作</th>
                    </tr>
                  </thead>
                  <tbody>
                    {models.map((m) => (
                      <tr key={m.id}>
                        <td>
                          <div style={{ fontWeight: 600 }}>{m.display_name}</div>
                          <div className="muted mono">
                            {m.id} · {m.model}
                          </div>
                        </td>
                        <td>
                          <div>{protocolLabels[m.protocol] ?? m.protocol}</div>
                          <div className="muted truncate" style={{ maxWidth: 240 }}>
                            {m.base_url}
                          </div>
                        </td>
                        <td>
                          <div className="row" style={{ gap: 5 }}>
                            <span className="badge badge-neutral">文本</span>
                            {m.vision && <span className="badge badge-blue">视觉</span>}
                            {m.audio && <span className="badge badge-violet">音频</span>}
                            {m.reasoning && <span className="badge badge-amber">推理</span>}
                          </div>
                        </td>
                        <td>
                          {m.disabled ? (
                            <span className="badge badge-neutral">已停用</span>
                          ) : (
                            <span className="badge badge-green">已启用</span>
                          )}
                        </td>
                        <td style={{ textAlign: 'right' }}>
                          <div className="row" style={{ justifyContent: 'flex-end', gap: 6 }}>
                            <button
                              type="button"
                              className="btn btn-sm"
                              onClick={() => handleTestModel(m, 'connectivity')}
                            >
                              <Wifi size={12} /> 连通
                            </button>
                            <button
                              type="button"
                              className="btn btn-sm"
                              onClick={() => handleTestModel(m, 'functional')}
                            >
                              <Play size={12} /> 实测
                            </button>
                            <button type="button" className="btn btn-sm" onClick={() => openEditModal(m)}>
                              编辑
                            </button>
                            <button
                              type="button"
                              className="btn btn-sm"
                              onClick={async () => {
                                try {
                                  await api.toggleTikuModel(m.id, !m.disabled);
                                  notify(m.disabled ? `已启用模型「${m.display_name}」` : `已停用模型「${m.display_name}」`);
                                  onRefreshModels();
                                } catch (err) {
                                  notify(err instanceof Error ? err.message : '切换模型状态失败', true);
                                }
                              }}
                            >
                              {m.disabled ? '启用' : '停用'}
                            </button>
                            <button
                              type="button"
                              className="btn btn-sm btn-danger"
                              onClick={async () => {
                                if (!window.confirm(`确定删除模型「${m.display_name}」吗？`)) return;
                                try {
                                  await api.deleteTikuModel(m.id);
                                  notify('模型已删除');
                                  onRefreshModels();
                                } catch (err) {
                                  notify(err instanceof Error ? err.message : '删除模型失败', true);
                                }
                              }}
                            >
                              <Trash2 size={12} />
                            </button>
                          </div>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        </>
      )}

      {tab === 'query' && (
        <div className="two-col">
          <div className="card">
            <div className="card-header">
              <div>
                <h2 className="card-title">在线查题</h2>
                <p className="card-subtitle">与后台自动测验共享精确缓存，命中缓存不消耗模型 Token</p>
              </div>
            </div>
            <form className="stack" onSubmit={handleQuerySubmit}>
              <div className="form-grid">
                <div className="field">
                  <label>答题模型</label>
                  <select className="select" value={queryModelId} onChange={(e) => setQueryModelId(e.target.value)}>
                    <option value="">默认模型</option>
                    {models
                      .filter((m) => !m.disabled)
                      .map((m) => (
                        <option key={m.id} value={m.id}>
                          {m.display_name}
                        </option>
                      ))}
                  </select>
                </div>
                <div className="field">
                  <label>题型</label>
                  <select className="select" value={queryType} onChange={(e) => setQueryType(e.target.value)}>
                    <option value="single">单选题</option>
                    <option value="multiple">多选题</option>
                    <option value="judgement">判断题</option>
                    <option value="completion">填空题</option>
                    <option value="short">简答题</option>
                  </select>
                </div>
              </div>
              <div className="field">
                <label>缓存模式</label>
                <select
                  className="select"
                  value={queryMode}
                  onChange={(e) => setQueryMode(e.target.value as 'cache_first' | 'always_llm')}
                >
                  <option value="cache_first">优先命中精确缓存</option>
                  <option value="always_llm">跳过缓存，实时调用模型</option>
                </select>
              </div>
              <div className="field">
                <label>题干</label>
                <textarea
                  className="textarea"
                  placeholder="请输入完整题目内容…"
                  value={queryTitle}
                  onChange={(e) => setQueryTitle(e.target.value)}
                />
              </div>
              <div className="field">
                <label>选项（每行一项，选填）</label>
                <textarea
                  className="textarea"
                  style={{ minHeight: 84 }}
                  placeholder={'A. 选项一\nB. 选项二'}
                  value={queryOptions}
                  onChange={(e) => setQueryOptions(e.target.value)}
                />
              </div>
              <div className="field">
                <div className="row-between">
                  <label>题目附图（选填，最多 4 张）</label>
                  <label className="btn btn-sm" style={{ cursor: 'pointer' }}>
                    <ImagePlus size={13} /> 添加图片
                    <input
                      type="file"
                      accept="image/*"
                      multiple
                      style={{ display: 'none' }}
                      onChange={(e) => {
                        handleAddImages(e.target.files);
                        e.target.value = '';
                      }}
                    />
                  </label>
                </div>
                {queryImages.length > 0 && (
                  <div className="row" style={{ gap: 8 }}>
                    {queryImages.map((src, idx) => (
                      <div key={idx} style={{ position: 'relative', width: 64, height: 64 }}>
                        <img
                          src={src}
                          alt={`题目图片 ${idx + 1}`}
                          style={{
                            width: '100%',
                            height: '100%',
                            objectFit: 'cover',
                            borderRadius: 8,
                            border: '1px solid var(--border)',
                          }}
                        />
                        <button
                          type="button"
                          className="btn btn-ghost btn-icon"
                          aria-label="移除图片"
                          onClick={() => setQueryImages((prev) => prev.filter((_, i) => i !== idx))}
                          style={{
                            position: 'absolute',
                            top: -6,
                            right: -6,
                            width: 20,
                            height: 20,
                            borderRadius: '50%',
                            background: 'var(--surface)',
                            border: '1px solid var(--border-strong)',
                          }}
                        >
                          <X size={11} />
                        </button>
                      </div>
                    ))}
                  </div>
                )}
              </div>
              <button type="submit" className="btn btn-primary" disabled={querying}>
                <Sparkles size={15} /> {querying ? '正在作答…' : '查询答案'}
              </button>
            </form>
          </div>

          <div className="card">
            <div className="card-header">
              <h2 className="card-title">作答结果</h2>
            </div>
            {!queryResult ? (
              <div className="empty-state">
                <Sparkles size={26} />
                <div>在左侧输入题目后即可查看结果与 Token 统计</div>
              </div>
            ) : (
              <div className="stack">
                <div className="row">
                  <span className={`badge ${queryResult.cache.hit ? 'badge-green' : 'badge-blue'}`}>
                    <CheckCircle2 size={12} /> {queryResult.cache.hit ? '精确缓存命中（0 Token）' : '实时模型作答'}
                  </span>
                  <span className="badge badge-neutral">{queryResult.latency_ms} ms</span>
                  {queryResult.usage.total_tokens !== undefined && queryResult.usage.total_tokens !== null && (
                    <span className="badge badge-neutral">Token {queryResult.usage.total_tokens}</span>
                  )}
                </div>
                <div
                  style={{
                    padding: 16,
                    borderRadius: 10,
                    background: 'var(--surface-subtle)',
                    border: '1px solid var(--border)',
                    whiteSpace: 'pre-wrap',
                    fontSize: 15,
                    fontWeight: 600,
                  }}
                >
                  {queryResult.answer || '（无有效答案）'}
                </div>
              </div>
            )}
          </div>
        </div>
      )}

      {tab === 'cache' && (
        <div className="card">
          <div className="card-header">
            <div className="tabs">
              <button
                type="button"
                className={`tab-btn ${cacheSubTab === 'cache' ? 'active' : ''}`}
                onClick={() => setCacheSubTab('cache')}
              >
                精确答案缓存
              </button>
              <button
                type="button"
                className={`tab-btn ${cacheSubTab === 'history' ? 'active' : ''}`}
                onClick={() => setCacheSubTab('history')}
              >
                查询历史
              </button>
            </div>
            {cacheSubTab === 'cache' && (
              <div className="row" style={{ gap: 10 }}>
                <label className="checkbox-row">
                  <input
                    type="checkbox"
                    checked={includeInvalidated}
                    onChange={(e) => setIncludeInvalidated(e.target.checked)}
                  />
                  <span>显示已失效</span>
                </label>
                <div style={{ position: 'relative' }}>
                  <Search
                    size={14}
                    style={{ position: 'absolute', left: 10, top: '50%', transform: 'translateY(-50%)', color: 'var(--muted)' }}
                  />
                  <input
                    className="input"
                    style={{ paddingLeft: 30, width: 220, height: 34 }}
                    placeholder="搜索缓存题目或答案…"
                    value={cacheSearch}
                    onChange={(e) => setCacheSearch(e.target.value)}
                  />
                </div>
              </div>
            )}
          </div>

          {cacheSubTab === 'cache' ? (
            cacheEntries.length === 0 ? (
              <div className="empty-state">
                <Database size={26} />
                <div>{includeInvalidated ? '暂无匹配的精确答案缓存记录' : '暂无生效中的精确答案缓存'}</div>
              </div>
            ) : (
              <>
                <div className="table-wrap">
                  <table className="table">
                    <thead>
                      <tr>
                        <th>题目</th>
                        <th>缓存答案</th>
                        <th>模型</th>
                        <th>状态</th>
                        <th>写入时间</th>
                        <th style={{ textAlign: 'right' }}>操作</th>
                      </tr>
                    </thead>
                    <tbody>
                      {cacheEntries.map((item) => (
                        <tr key={item.id}>
                          <td style={{ maxWidth: 340 }}>
                            <div className="truncate" title={item.question_title}>
                              {item.question_title}
                            </div>
                            {item.question_options && (
                              <div className="muted truncate" title={item.question_options}>
                                {item.question_options}
                              </div>
                            )}
                          </td>
                          <td style={{ maxWidth: 220, fontWeight: 550 }}>{item.answer}</td>
                          <td className="mono">{item.offering_id}</td>
                          <td>
                            {item.invalidated_at ? (
                              <span className="badge badge-neutral">已失效</span>
                            ) : (
                              <span className="badge badge-green">生效中</span>
                            )}
                          </td>
                          <td className="muted">{formatRelativeTime(item.created_at)}</td>
                          <td style={{ textAlign: 'right' }}>
                            {!item.invalidated_at && (
                              <button
                                type="button"
                                className="btn btn-sm btn-danger"
                                onClick={() => handleInvalidateCache(item.id)}
                              >
                                失效缓存
                              </button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                {cacheTotalPages > 1 && (
                  <div className="row-between" style={{ marginTop: 14, paddingTop: 12, borderTop: '1px solid var(--border)' }}>
                    <span className="muted">
                      第 {cachePage + 1} / {cacheTotalPages} 页 · 共 {cacheTotal} 条
                    </span>
                    <div className="row" style={{ gap: 6 }}>
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={cachePage === 0}
                        onClick={() => setCachePage((p) => Math.max(0, p - 1))}
                      >
                        <ChevronLeft size={14} /> 上一页
                      </button>
                      <button
                        type="button"
                        className="btn btn-sm"
                        disabled={cachePage + 1 >= cacheTotalPages}
                        onClick={() => setCachePage((p) => Math.min(cacheTotalPages - 1, p + 1))}
                      >
                        下一页 <ChevronRight size={14} />
                      </button>
                    </div>
                  </div>
                )}
              </>
            )
          ) : queryHistory.length === 0 ? (
            <div className="empty-state">
              <Database size={26} />
              <div>暂无查询历史记录</div>
            </div>
          ) : (
            <>
              <div className="table-wrap">
                <table className="table">
                  <thead>
                    <tr>
                      <th>时间</th>
                      <th>模型</th>
                      <th>来源</th>
                      <th>答案摘要</th>
                      <th>耗时</th>
                    </tr>
                  </thead>
                  <tbody>
                    {queryHistory.map((row) => (
                      <tr key={row.request_id}>
                        <td className="muted">{formatRelativeTime(row.created_at)}</td>
                        <td className="mono">{row.offering_id}</td>
                        <td>
                          <span className={`badge ${row.cache_hit ? 'badge-green' : 'badge-blue'}`}>
                            {row.cache_hit ? '缓存命中' : '模型调用'}
                          </span>
                        </td>
                        <td style={{ maxWidth: 320 }} className="truncate">
                          {row.answer || row.status}
                        </td>
                        <td className="muted">{row.latency_ms} ms</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              {historyTotalPages > 1 && (
                <div className="row-between" style={{ marginTop: 14, paddingTop: 12, borderTop: '1px solid var(--border)' }}>
                  <span className="muted">
                    第 {historyPage + 1} / {historyTotalPages} 页 · 共 {historyTotal} 条
                  </span>
                  <div className="row" style={{ gap: 6 }}>
                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={historyPage === 0}
                      onClick={() => setHistoryPage((p) => Math.max(0, p - 1))}
                    >
                      <ChevronLeft size={14} /> 上一页
                    </button>
                    <button
                      type="button"
                      className="btn btn-sm"
                      disabled={historyPage + 1 >= historyTotalPages}
                      onClick={() => setHistoryPage((p) => Math.min(historyTotalPages - 1, p + 1))}
                    >
                      下一页 <ChevronRight size={14} />
                    </button>
                  </div>
                </div>
              )}
            </>
          )}
        </div>
      )}

      {editorOpen && (
        <div className="modal-backdrop" onClick={() => setEditorOpen(false)}>
          <div className="modal modal-lg" onClick={(e) => e.stopPropagation()}>
            <div className="modal-header">
              <h3 className="card-title">{editingId ? `编辑模型 · ${editingId}` : '添加上游模型'}</h3>
              <button type="button" className="btn btn-ghost btn-icon" onClick={() => setEditorOpen(false)}>
                <X size={16} />
              </button>
            </div>
            <form onSubmit={handleSaveModel}>
              <div className="modal-body">
                <div className="form-grid">
                  <div className="field">
                    <label>上游协议</label>
                    <select
                      className="select"
                      value={form.protocol}
                      onChange={(e) => setForm({ ...form, protocol: e.target.value })}
                    >
                      {protocols.map((p) => (
                        <option key={p} value={p}>
                          {protocolLabels[p] ?? p}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div className="field">
                    <label>服务商标识（选填，用于能力补全）</label>
                    <input
                      className="input"
                      placeholder="例如：openai / anthropic / google / deepseek"
                      value={form.vendor}
                      onChange={(e) => setForm({ ...form, vendor: e.target.value })}
                    />
                  </div>
                </div>

                <div className="field">
                  <label>接口地址（Base URL）</label>
                  <input
                    className="input"
                    required
                    placeholder="https://api.openai.com/v1"
                    value={form.base_url}
                    onChange={(e) => setForm({ ...form, base_url: e.target.value })}
                  />
                </div>

                <div className="field">
                  <label>API Key {editingId ? '（留空则保留已保存密钥）' : ''}</label>
                  <input
                    className="input"
                    type="password"
                    placeholder={form.protocol === 'ollama-chat' ? '本地 Ollama 可留空' : 'sk-...'}
                    value={form.api_key}
                    onChange={(e) => setForm({ ...form, api_key: e.target.value })}
                  />
                </div>

                <div className="row">
                  <button type="button" className="btn btn-sm" onClick={handleReachability}>
                    <Wifi size={13} /> 探测连通性
                  </button>
                  <button type="button" className="btn btn-sm" disabled={discovering} onClick={handleDiscover}>
                    <RefreshCw size={13} /> {discovering ? '正在拉取模型列表…' : '拉取上游模型目录'}
                  </button>
                </div>

                {discovered.length > 0 && (
                  <div
                    style={{
                      maxHeight: 150,
                      overflowY: 'auto',
                      border: '1px solid var(--border)',
                      borderRadius: 8,
                      padding: 8,
                      display: 'flex',
                      flexWrap: 'wrap',
                      gap: 6,
                    }}
                  >
                    {discovered.map((d) => (
                      <button
                        key={d.id}
                        type="button"
                        className="btn btn-sm"
                        onClick={() => applyDiscoveredModel(d)}
                      >
                        {d.id}
                      </button>
                    ))}
                  </div>
                )}

                <div className="form-grid">
                  <div className="field">
                    <label>模型内部标识</label>
                    <input
                      className="input mono"
                      required
                      disabled={Boolean(editingId)}
                      placeholder="例如：gpt-4o-mini"
                      value={form.id}
                      onChange={(e) => setForm({ ...form, id: e.target.value })}
                    />
                  </div>
                  <div className="field">
                    <label>上游模型名称</label>
                    <input
                      className="input mono"
                      required
                      placeholder="例如：gpt-4o-mini"
                      value={form.model}
                      onChange={(e) => setForm({ ...form, model: e.target.value })}
                    />
                  </div>
                </div>

                <div className="form-grid">
                  <div className="field">
                    <label>显示名称</label>
                    <input
                      className="input"
                      required
                      placeholder="例如：GPT-4o Mini"
                      value={form.display_name}
                      onChange={(e) => setForm({ ...form, display_name: e.target.value })}
                    />
                  </div>
                  <div className="field">
                    <label>最大输出 Token</label>
                    <input
                      className="input"
                      type="number"
                      min={64}
                      max={32768}
                      value={form.max_output_tokens}
                      onChange={(e) => setForm({ ...form, max_output_tokens: Number(e.target.value) })}
                    />
                  </div>
                </div>

                <div className="row" style={{ gap: 16 }}>
                  <label className="checkbox-row">
                    <input
                      type="checkbox"
                      checked={form.vision}
                      onChange={(e) => setForm({ ...form, vision: e.target.checked })}
                    />
                    <span>支持图片视觉</span>
                  </label>
                  <label className="checkbox-row">
                    <input
                      type="checkbox"
                      checked={form.audio}
                      onChange={(e) => setForm({ ...form, audio: e.target.checked })}
                    />
                    <span>支持原生音频</span>
                  </label>
                  <label className="checkbox-row">
                    <input
                      type="checkbox"
                      checked={form.reasoning}
                      onChange={(e) => setForm({ ...form, reasoning: e.target.checked })}
                    />
                    <span>支持推理思考</span>
                  </label>
                </div>
              </div>
              <div className="modal-footer">
                <button type="button" className="btn" onClick={() => setEditorOpen(false)}>
                  取消
                </button>
                <button type="submit" className="btn btn-primary" disabled={savingModel}>
                  {savingModel ? '保存中…' : '保存并热加载'}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}

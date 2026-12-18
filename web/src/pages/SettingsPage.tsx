import React, { useEffect, useState } from 'react';
import { Lock, Monitor, Moon, Save, Sun } from 'lucide-react';
import { RuntimeMetrics, RuntimeSettings, api } from '../api/client';
import { ColorScheme, ThemeMode, useAppearance } from '../theme/appearance';

interface Props {
  settings: RuntimeSettings | null;
  metrics: RuntimeMetrics | null;
  onUpdated: (settings: RuntimeSettings) => void;
  notify: (msg: string, isError?: boolean) => void;
}

const schemes: {
  id: ColorScheme;
  name: string;
  desc: string;
  navColor: string;
  bgColor: string;
  accentColor: string;
}[] = [
  {
    id: 'graphite',
    name: '石墨',
    desc: '沉稳深灰侧栏与柔和蓝灰主色',
    navColor: '#1d2026',
    bgColor: '#f7f8fa',
    accentColor: '#4969ce',
  },
  {
    id: 'grove',
    name: '青禾',
    desc: '自然柔和的松绿与浅草纸色调',
    navColor: '#eff2ea',
    bgColor: '#f6f7f2',
    accentColor: '#2d7159',
  },
  {
    id: 'indigo',
    name: '靛蓝',
    desc: '深海蓝紫侧栏与清澈靛青强调',
    navColor: '#1a2341',
    bgColor: '#f5f6fb',
    accentColor: '#6655ca',
  },
];

export function SettingsPage({ settings, metrics, onUpdated, notify }: Props) {
  const { scheme, mode, setScheme, setMode } = useAppearance();
  const [form, setForm] = useState<RuntimeSettings | null>(settings);
  const [saving, setSaving] = useState(false);

  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [changingPwd, setChangingPwd] = useState(false);

  useEffect(() => {
    if (settings) setForm(settings);
  }, [settings]);

  const handleSaveRuntime = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form) return;
    setSaving(true);
    try {
      const res = await api.updateRuntimeSettings(form);
      onUpdated(res.settings);
      notify('并发与请求节奏已保存并即时生效');
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存失败', true);
    } finally {
      setSaving(false);
    }
  };

  const handleChangePassword = async (e: React.FormEvent) => {
    e.preventDefault();
    if (newPassword.length < 8) {
      notify('新密码长度至少需要 8 位', true);
      return;
    }
    if (newPassword !== confirmPassword) {
      notify('两次输入的新密码不一致', true);
      return;
    }
    setChangingPwd(true);
    try {
      await api.changePassword(currentPassword, newPassword);
      setCurrentPassword('');
      setNewPassword('');
      setConfirmPassword('');
      notify('管理员密码已更新，其余历史会话已自动失效');
    } catch (err) {
      notify(err instanceof Error ? err.message : '修改密码失败', true);
    } finally {
      setChangingPwd(false);
    }
  };

  return (
    <div className="stack" style={{ gap: 20 }}>
      <div className="card">
        <div className="card-header">
          <div>
            <h2 className="card-title">界面外观</h2>
            <p className="card-subtitle">选择喜欢的配色风格与浅色/深色模式</p>
          </div>
          <div className="tabs">
            {(
              [
                { id: 'system', label: '跟随系统', icon: Monitor },
                { id: 'light', label: '浅色', icon: Sun },
                { id: 'dark', label: '深色', icon: Moon },
              ] as { id: ThemeMode; label: string; icon: typeof Sun }[]
            ).map(({ id, label, icon: Icon }) => (
              <button
                key={id}
                type="button"
                className={`tab-btn ${mode === id ? 'active' : ''}`}
                onClick={() => setMode(id)}
                style={{ display: 'inline-flex', alignItems: 'center', gap: 5 }}
              >
                <Icon size={13} /> {label}
              </button>
            ))}
          </div>
        </div>

        <div className="scheme-grid">
          {schemes.map((item) => (
            <button
              key={item.id}
              type="button"
              className={`scheme-card ${scheme === item.id ? 'active' : ''}`}
              onClick={() => setScheme(item.id)}
            >
              <div className="scheme-preview">
                <div className="scheme-preview-nav" style={{ background: item.navColor }} />
                <div className="scheme-preview-main" style={{ background: item.bgColor }}>
                  <div className="scheme-preview-bar" style={{ width: '58%', background: item.accentColor }} />
                  <div className="scheme-preview-bar" style={{ width: '84%', background: '#cfd6e0' }} />
                  <div className="scheme-preview-bar" style={{ width: '40%', background: '#dde3ec' }} />
                </div>
              </div>
              <div>
                <div style={{ fontWeight: 650 }}>{item.name}</div>
                <div className="muted">{item.desc}</div>
              </div>
            </button>
          ))}
        </div>
      </div>

      {form && (
        <div className="card">
          <div className="card-header">
            <div>
              <h2 className="card-title">并发与请求节奏</h2>
              <p className="card-subtitle">
                当前自适应请求间隔 {metrics?.current_interval_ms ?? form.request_interval_ms} ms · 上游总请求{' '}
                {metrics?.upstream_request_count ?? 0} 次 · 触发退让 {metrics?.upstream_throttles ?? 0} 次
              </p>
            </div>
          </div>

          <form className="stack" onSubmit={handleSaveRuntime}>
            <div className="form-grid">
              <div className="field">
                <label>全局任务并发上限（1–256）</label>
                <input
                  className="input"
                  type="number"
                  min={1}
                  max={256}
                  value={form.global_concurrency}
                  onChange={(e) => setForm({ ...form, global_concurrency: Number(e.target.value) })}
                />
              </div>
              <div className="field">
                <label>单账号任务并发上限（1–64）</label>
                <input
                  className="input"
                  type="number"
                  min={1}
                  max={64}
                  value={form.per_account_concurrency}
                  onChange={(e) => setForm({ ...form, per_account_concurrency: Number(e.target.value) })}
                />
              </div>
              <div className="field">
                <label>课程同步章节并发（1–64）</label>
                <input
                  className="input"
                  type="number"
                  min={1}
                  max={64}
                  value={form.chapter_concurrency}
                  onChange={(e) => setForm({ ...form, chapter_concurrency: Number(e.target.value) })}
                />
              </div>
              <div className="field">
                <label>题库查询并发上限（1–32）</label>
                <input
                  className="input"
                  type="number"
                  min={1}
                  max={32}
                  value={form.tiku_concurrency}
                  onChange={(e) => setForm({ ...form, tiku_concurrency: Number(e.target.value) })}
                />
              </div>
              <div className="field">
                <label>题库精确缓存有效期（天）</label>
                <input
                  className="input"
                  type="number"
                  min={1}
                  max={3650}
                  value={form.tiku_cache_ttl_days}
                  onChange={(e) => setForm({ ...form, tiku_cache_ttl_days: Number(e.target.value) })}
                />
              </div>
              <div className="field">
                <label>上游请求基准间隔（毫秒，50–10000）</label>
                <input
                  className="input"
                  type="number"
                  min={50}
                  max={10000}
                  value={form.request_interval_ms}
                  onChange={(e) => setForm({ ...form, request_interval_ms: Number(e.target.value) })}
                />
              </div>
              <div className="field">
                <label>自适应请求间隔下限（毫秒，≥ 50）</label>
                <input
                  className="input"
                  type="number"
                  min={50}
                  max={form.request_interval_ms}
                  value={form.request_interval_floor_ms}
                  onChange={(e) => setForm({ ...form, request_interval_floor_ms: Number(e.target.value) })}
                />
              </div>
            </div>

            <div>
              <button type="submit" className="btn btn-primary" disabled={saving}>
                <Save size={15} /> {saving ? '保存中…' : '保存并立即生效'}
              </button>
            </div>
          </form>
        </div>
      )}

      <div className="card">
        <div className="card-header">
          <div>
            <h2 className="card-title">访问安全</h2>
            <p className="card-subtitle">修改管理控制台访问密码</p>
          </div>
        </div>
        <form className="stack" onSubmit={handleChangePassword} style={{ maxWidth: 460 }}>
          <div className="field">
            <label>当前密码</label>
            <input
              className="input"
              type="password"
              required
              value={currentPassword}
              onChange={(e) => setCurrentPassword(e.target.value)}
            />
          </div>
          <div className="field">
            <label>新密码（至少 8 位）</label>
            <input
              className="input"
              type="password"
              required
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
            />
          </div>
          <div className="field">
            <label>确认新密码</label>
            <input
              className="input"
              type="password"
              required
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
            />
          </div>
          <div>
            <button type="submit" className="btn btn-primary" disabled={changingPwd}>
              <Lock size={15} /> {changingPwd ? '更新中…' : '修改密码'}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

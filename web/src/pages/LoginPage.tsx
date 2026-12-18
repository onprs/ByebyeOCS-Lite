import React, { useState } from 'react';
import { Lock, Moon, Sun, Zap } from 'lucide-react';
import { api, ApiError } from '../api/client';
import { useAppearance } from '../theme/appearance';

interface Props {
  initialized: boolean;
  onSuccess: () => void;
}

export function LoginPage({ initialized, onSuccess }: Props) {
  const { resolvedTheme, setMode } = useAppearance();
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    if (!initialized) {
      if (password.length < 8) {
        setError('访问密码至少需要 8 位字符');
        return;
      }
      if (password !== confirm) {
        setError('两次输入的密码不一致');
        return;
      }
    }
    setSubmitting(true);
    try {
      if (!initialized) {
        await api.setupPassword(password);
      } else {
        await api.login(password);
      }
      onSuccess();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : '操作失败，请重试');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="auth-page">
      <div className="auth-card">
        <div className="row-between">
          <div className="row" style={{ gap: 10 }}>
            <span className="brand-mark">
              <Zap size={16} />
            </span>
            <div>
              <div style={{ fontWeight: 700, fontSize: 16 }}>ByebyeOCS Lite</div>
              <div className="muted">{initialized ? '个人托管控制台' : '首次使用初始化'}</div>
            </div>
          </div>
          <button
            type="button"
            className="btn btn-ghost btn-icon"
            title="切换浅色/深色模式"
            onClick={() => setMode(resolvedTheme === 'dark' ? 'light' : 'dark')}
          >
            {resolvedTheme === 'dark' ? <Sun size={16} /> : <Moon size={16} />}
          </button>
        </div>

        <form className="stack" onSubmit={handleSubmit}>
          <div className="field">
            <label htmlFor="admin-password">{initialized ? '管理员密码' : '设置管理员密码'}</label>
            <input
              id="admin-password"
              className="input"
              type="password"
              autoFocus
              autoComplete={initialized ? 'current-password' : 'new-password'}
              placeholder={initialized ? '请输入管理控制台密码' : '至少 8 位字符'}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>

          {!initialized && (
            <div className="field">
              <label htmlFor="admin-password-confirm">确认管理员密码</label>
              <input
                id="admin-password-confirm"
                className="input"
                type="password"
                autoComplete="new-password"
                placeholder="请再次输入密码"
                value={confirm}
                onChange={(e) => setConfirm(e.target.value)}
              />
            </div>
          )}

          {error && <div className="alert alert-error">{error}</div>}

          <button type="submit" className="btn btn-primary" disabled={submitting} style={{ width: '100%', height: 40 }}>
            <Lock size={15} />
            {submitting ? '正在验证…' : initialized ? '登录控制台' : '完成初始化并进入'}
          </button>
        </form>
      </div>
    </div>
  );
}

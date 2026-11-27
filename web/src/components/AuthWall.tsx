import { useEffect, useState } from 'react'
import { getConfig, saveConfig, UNAUTHORIZED_EVENT } from '../lib/api'

interface Scope {
  admin: boolean
}

export function AuthWall() {
  const [scope, setScope] = useState<Scope | null>(null)
  const [apiKey, setApiKey] = useState('')
  const [adminKey, setAdminKey] = useState('')

  useEffect(() => {
    const handler = (event: Event) => {
      const detail = (event as CustomEvent<Scope>).detail
      const config = getConfig()
      setApiKey(config.apiKey)
      setAdminKey(config.adminKey)
      setScope(detail || { admin: false })
    }
    window.addEventListener(UNAUTHORIZED_EVENT, handler)
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, handler)
  }, [])

  if (!scope) return null

  const config = getConfig()
  const submit = () => {
    saveConfig({ ...config, apiKey, adminKey })
    setScope(null)
  }

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true">
      <div className="modal">
        <h2>需要访问密钥</h2>
        <p className="desc">
          {scope.admin
            ? '该操作需要管理员密钥（X-Admin-Key）。密钥只保存在当前浏览器 localStorage 中。'
            : 'API 已启用访问保护（X-API-Key）。请输入部署时配置的读取密钥。'}
        </p>
        {!scope.admin && (
          <div className="field">
            <label htmlFor="auth-api-key">API 读取密钥</label>
            <input
              id="auth-api-key"
              className="input"
              type="password"
              value={apiKey}
              onChange={(e) => setApiKey(e.target.value)}
              placeholder="TRENDRADAR_API_KEY"
              autoFocus
            />
          </div>
        )}
        <div className="field">
          <label htmlFor="auth-admin-key">管理员密钥</label>
          <input
            id="auth-admin-key"
            className="input"
            type="password"
            value={adminKey}
            onChange={(e) => setAdminKey(e.target.value)}
            placeholder="TRENDRADAR_ADMIN_KEY"
            autoFocus={scope.admin}
          />
        </div>
        <p className="inline-note">
          未配置服务端密钥时（仅本地单用户模式），这里可以留空。公网部署必须设置
          TRENDRADAR_API_KEY 与 TRENDRADAR_ADMIN_KEY，并使用 TLS。
        </p>
        <div className="modal-actions">
          <button className="btn ghost" onClick={() => setScope(null)}>
            稍后
          </button>
          <button className="btn primary" onClick={submit}>
            保存并重试
          </button>
        </div>
      </div>
    </div>
  )
}

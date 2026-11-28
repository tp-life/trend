import { useState } from 'react'
import { api, getConfig, saveConfig, type ApiError } from '../lib/api'
import { useApi } from '../lib/useApi'
import { useToast, PageHeader, Icon, Badge } from '../components/common'
import { getPreferences, savePreferences, type Preferences } from '../lib/prefs'

export function SettingsPage() {
  const [config, setConfig] = useState(getConfig())
  const [prefs, setPrefs] = useState<Preferences>(getPreferences())
  const [keywordInput, setKeywordInput] = useState(() => getPreferences().watchKeywords.join(', '))
  const [checking, setChecking] = useState(false)
  const [checked, setChecked] = useState<string | null>(null)
  const { data: runtime, reload: reloadRuntime } = useApi((signal) => api.runtime(signal))
  const toast = useToast()

  const save = () => {
    if (!config.apiBase.trim()) {
      toast.push('API 基础路径不能为空', 'error')
      return
    }
    saveConfig(config)
    toast.push('设置已保存；页面数据会自动重新加载', 'success')
  }

  const saveReadingPrefs = () => {
    const combined: Preferences = {
      ...prefs,
      watchKeywords: keywordInput
        .split(/[,，]/)
        .map((item) => item.trim())
        .filter(Boolean),
    }
    savePreferences(combined)
    setPrefs(combined)
    toast.push('阅读偏好已保存', 'success')
  }

  const verify = async () => {
    saveConfig(config)
    setChecking(true)
    setChecked(null)
    try {
      const result = await api.adminCheck()
      setChecked(`验证成功（actor: ${result.actor}）`)
      toast.push('管理员密钥验证通过', 'success')
    } catch (err) {
      const apiErr = err as ApiError
      setChecked(`验证失败：${apiErr.message}`)
      toast.push(apiErr.message, 'error')
    } finally {
      setChecking(false)
    }
  }

  return (
    <div className="page" style={{ maxWidth: 900 }}>
      <PageHeader
        eyebrow="Settings"
        title="设置与访问密钥"
        sub="密钥只保存在当前浏览器的 localStorage 中。公网部署必须启用 API 认证与 TLS，并且不要在前端仓库中硬编码密钥。"
      />

      <section className="card card-pad">
        <h2 style={{ fontSize: 15, marginBottom: 14 }}>API 连接</h2>
        <div className="field" style={{ marginBottom: 12 }}>
          <label htmlFor="api-base">API 基础路径</label>
          <input
            id="api-base"
            className="input"
            value={config.apiBase}
            onChange={(e) => setConfig({ ...config, apiBase: e.target.value })}
            placeholder="/api/v1"
          />
          <span className="inline-note">
            同域部署默认使用 <code>/api/v1</code>；本地 Vite 开发会代理到 8080 端口。
          </span>
        </div>
        <div className="field" style={{ marginBottom: 12 }}>
          <label htmlFor="api-key">API 读取密钥（TRENDRADAR_API_KEY）</label>
          <input
            id="api-key"
            className="input"
            type="password"
            value={config.apiKey}
            onChange={(e) => setConfig({ ...config, apiKey: e.target.value })}
            placeholder="未启用读取保护时留空"
            autoComplete="off"
          />
        </div>
        <div className="field">
          <label htmlFor="admin-key">管理员密钥（TRENDRADAR_ADMIN_KEY）</label>
          <input
            id="admin-key"
            className="input"
            type="password"
            value={config.adminKey}
            onChange={(e) => setConfig({ ...config, adminKey: e.target.value })}
            placeholder="用于数据源授权、合并/拆分、生成报告"
            autoComplete="off"
          />
        </div>
        <div className="btn-row" style={{ marginTop: 16 }}>
          <button className="btn primary" onClick={save}>
            <Icon name="check" size={14} /> 保存设置
          </button>
          <button className="btn" onClick={verify} disabled={checking}>
            {checking ? '验证中…' : '验证管理员密钥'}
          </button>
          {checked && <span className="inline-note">{checked}</span>}
        </div>
      </section>

      <section className="card card-pad" style={{ marginTop: 16 }}>
        <h2 style={{ fontSize: 15, marginBottom: 10 }}>默认阅读偏好</h2>
        <div className="grid grid-2" style={{ gap: 12 }}>
          <div className="field">
            <label htmlFor="pref-region">默认区域筛选</label>
            <select
              id="pref-region"
              className="select"
              value={prefs.region}
              onChange={(e) => setPrefs({ ...prefs, region: e.target.value })}
            >
              <option value="">全部区域</option>
              <option value="CN">中国</option>
              <option value="US">美国</option>
              <option value="GB">英国</option>
              <option value="JP">日本</option>
              <option value="EU">欧洲</option>
              <option value="global">全球</option>
            </select>
          </div>
          <div className="field">
            <label htmlFor="pref-language">默认语言筛选</label>
            <select
              id="pref-language"
              className="select"
              value={prefs.language}
              onChange={(e) => setPrefs({ ...prefs, language: e.target.value })}
            >
              <option value="">全部语言</option>
              <option value="zh">中文</option>
              <option value="en">英文</option>
              <option value="ja">日文</option>
              <option value="ko">韩文</option>
              <option value="ru">俄文</option>
              <option value="und">未识别</option>
            </select>
          </div>
        </div>
        <div className="field" style={{ marginTop: 12 }}>
          <label htmlFor="pref-keywords">关注关键词（逗号分隔）</label>
          <input
            id="pref-keywords"
            className="input"
            value={keywordInput}
            onChange={(e) => setKeywordInput(e.target.value)}
            placeholder="例如：AI, 芯片, 开源"
          />
          <span className="inline-note">
            关注关键词用于总览页的「关注词命中」面板；区域与语言作为热点雷达的默认筛选。
          </span>
        </div>
        <div className="btn-row" style={{ marginTop: 12 }}>
          <button className="btn" onClick={saveReadingPrefs}>
            <Icon name="check" size={14} /> 保存阅读偏好
          </button>
        </div>
      </section>

      <section className="card card-pad" style={{ marginTop: 16 }}>
        <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 12 }}>
          <h2 style={{ fontSize: 15 }}>无头浏览器与定时调度引擎</h2>
          <button className="btn small" onClick={reloadRuntime}>
            <Icon name="refresh" size={12} /> 检测状态
          </button>
        </div>
        {runtime ? (
          <>
            <div className="pill-row" style={{ marginBottom: 10 }}>
              <Badge tone={runtime.browser.available ? 'teal' : 'red'}>
                {runtime.browser.available ? '无头浏览器已就绪' : '未检测到浏览器'}
              </Badge>
              <span className="tag">运行模式：{runtime.browser.mode}</span>
              <span className="tag">并发标签页上限：{runtime.browser.max_concurrency}</span>
              <span className="tag">单页超时：{runtime.browser.timeout_seconds}s</span>
              <span className="tag">默认时区：{runtime.default_timezone}</span>
              <span className="tag">
                无头浏览器源：{runtime.headless_enabled} / {runtime.headless_sources} 已启用
              </span>
            </div>
            <div className="inline-note">
              {runtime.browser.message}
              {runtime.browser.target && (
                <>
                  {' · '}
                  <span className="mono">{runtime.browser.target}</span>
                </>
              )}
            </div>
            <div className="inline-note" style={{ marginTop: 6 }}>
              支持内置站点预设：<span className="mono">{runtime.presets.join(', ')}</span>。可在「数据源」页单独或批量配置采集时机（固定间隔 / 每日定点 / Cron 表达式 + 活跃时段）。
            </div>
          </>
        ) : (
          <div className="inline-note">正在读取运行环境状态…</div>
        )}
      </section>

      <section className="card card-pad" style={{ marginTop: 16 }}>
        <h2 style={{ fontSize: 15, marginBottom: 10 }}>安全与部署提示</h2>
        <ul style={{ margin: 0, paddingLeft: 18, color: 'var(--ink-soft)', fontSize: 12.5 }}>
          <li>单用户本地模式可以留空密钥；公网暴露前必须设置两个密钥并通过反向代理启用 TLS。</li>
          <li>管理类写操作会写入审计日志（actor 来自管理端请求头）。</li>
          <li>日志不会记录密钥；请不要把密钥写入 .env 后提交到版本库。</li>
          <li>数据源授权未知值保持 null，未批准来源不会采集。RSS 源需要逐站审查。</li>
          <li>API 提供分页、过滤与基础限流；热点与机会分数是内部启发式指标，不是投资建议。</li>
        </ul>
      </section>

      <section className="card card-pad" style={{ marginTop: 16 }}>
        <h2 style={{ fontSize: 15, marginBottom: 10 }}>常用接口</h2>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th>方法</th>
                <th>路径</th>
                <th>说明</th>
              </tr>
            </thead>
            <tbody>
              {[
                ['GET', '/api/v1/events', '事件列表，支持 region/category/status/sort/cursor'],
                ['GET', '/api/v1/events/{id}', '事件详情、来源、证据、情感和机会'],
                ['GET', '/api/v1/events/{id}/timeline', '热度快照曲线与数据质量'],
                ['GET', '/api/v1/trends', '趋势信号，缺失数据标记 data_insufficient'],
                ['GET', '/api/v1/opportunities', '机会假设列表'],
                ['GET', '/api/v1/reports', '日报 / 周报'],
                ['GET', '/api/v1/sources', '授权矩阵、采集时机与来源健康'],
                ['POST', '/api/v1/sources', '新增无头浏览器或自定义数据源（管理员）'],
                ['POST', '/api/v1/sources/{code}/run', '立即触发单源采集任务（管理员）'],
                ['POST', '/api/v1/sources/schedule/batch', '批量配置定时采集时机（管理员）'],
                ['GET', '/api/v1/system/runtime', '无头浏览器就绪状态与调度环境'],
                ['POST', '/api/v1/events/{id}/merge-review', '人工合并（管理员）'],
                ['POST', '/api/v1/events/{id}/split-review', '人工拆分（管理员）'],
              ].map(([method, path, note]) => (
                <tr key={path}>
                  <td className="mono">{method}</td>
                  <td className="mono">{path}</td>
                  <td>{note}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  )
}

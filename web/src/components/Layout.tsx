import { useEffect, useRef, useState } from 'react'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router-dom'
import { CONFIG_CHANGED_EVENT, getConfig } from '../lib/api'
import { Icon, type IconName } from './common'
import { AuthWall } from './AuthWall'

const NAV_PRIMARY: Array<{ to: string; label: string; icon: IconName; exact?: boolean }> = [
  { to: '/', label: '今日总览', icon: 'dashboard', exact: true },
  { to: '/events', label: '热点雷达', icon: 'radar' },
  { to: '/opportunities', label: '商业机会', icon: 'target' },
  { to: '/reports', label: '分析报告', icon: 'report' },
]

const NAV_MANAGE: Array<{ to: string; label: string; icon: IconName }> = [
  { to: '/sources', label: '新闻源管理', icon: 'source' },
  { to: '/reviews', label: '聚类复核', icon: 'review' },
  { to: '/settings', label: '偏好与设置', icon: 'settings' },
]

const TITLES: Record<string, string> = {
  '/': '今日总览',
  '/events': '热点雷达',
  '/opportunities': '商业机会',
  '/reviews': '聚类复核',
  '/reports': '分析报告',
  '/sources': '新闻源管理',
  '/settings': '偏好与设置',
}

function titleFor(pathname: string): string {
  if (pathname.startsWith('/events/')) return '事件详情'
  if (pathname.startsWith('/opportunities/')) return '机会详情'
  return TITLES[pathname] || 'TrendRadar'
}

function getInitialTheme(): 'light' | 'dark' {
  const attr = document.documentElement.getAttribute('data-theme')
  if (attr === 'dark' || attr === 'light') return attr
  return localStorage.getItem('trendradar.theme') === 'dark' ? 'dark' : 'light'
}

export function Layout() {
  const location = useLocation()
  const navigate = useNavigate()
  const searchRef = useRef<HTMLInputElement | null>(null)
  const [quickQ, setQuickQ] = useState('')
  const [theme, setTheme] = useState<'light' | 'dark'>(getInitialTheme)
  const [adminConfigured, setAdminConfigured] = useState(!!getConfig().adminKey)
  const [today] = useState(() =>
    new Date().toLocaleDateString('zh-CN', {
      month: 'long',
      day: 'numeric',
      weekday: 'short',
    }),
  )

  useEffect(() => {
    const handler = () => setAdminConfigured(!!getConfig().adminKey)
    window.addEventListener(CONFIG_CHANGED_EVENT, handler)
    return () => window.removeEventListener(CONFIG_CHANGED_EVENT, handler)
  }, [])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        searchRef.current?.focus()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const toggleTheme = () => {
    const next = theme === 'dark' ? 'light' : 'dark'
    setTheme(next)
    document.documentElement.setAttribute('data-theme', next)
    localStorage.setItem('trendradar.theme', next)
  }

  const submitQuickSearch = (e: React.FormEvent) => {
    e.preventDefault()
    const trimmed = quickQ.trim()
    if (!trimmed) {
      navigate('/events')
      return
    }
    navigate(`/events?q=${encodeURIComponent(trimmed)}&channel=latest`)
    searchRef.current?.blur()
  }

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <NavLink to="/" className="brand">
          <span className="brand-mark" />
          <span>
            <span className="brand-name">TrendRadar</span>
            <span className="brand-tag" style={{ display: 'block' }}>
              热点情报工作台
            </span>
          </span>
        </NavLink>

        <nav className="nav-group" aria-label="情报浏览">
          <div className="nav-label">情报</div>
          {NAV_PRIMARY.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.exact}
              className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}
            >
              <Icon name={item.icon} />
              <span>{item.label}</span>
            </NavLink>
          ))}
        </nav>

        <nav className="nav-group" aria-label="系统管理">
          <div className="nav-label">工作台</div>
          {NAV_MANAGE.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              className={({ isActive }) => `nav-link ${isActive ? 'active' : ''}`}
            >
              <Icon name={item.icon} />
              <span>{item.label}</span>
            </NavLink>
          ))}
        </nav>

        <div className="sidebar-foot">
          <button
            type="button"
            className="theme-toggle"
            onClick={toggleTheme}
            aria-label="切换深浅色主题"
          >
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 7 }}>
              <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={14} />
              <span>{theme === 'dark' ? '浅色模式' : '深色模式'}</span>
            </span>
            <span className="mono" style={{ fontSize: 10.5, color: 'var(--ink-faint)' }}>
              {theme === 'dark' ? 'DARK' : 'LIGHT'}
            </span>
          </button>
          <div className="sidebar-note">
            零认证主流新闻聚合 · 趋势非预测，机会为假设
          </div>
        </div>
      </aside>

      <div className="main-wrap">
        <div className="topbar">
          <div className="topbar-left">
            <div className="topbar-title">{titleFor(location.pathname)}</div>
            <form className="topbar-search" onSubmit={submitQuickSearch}>
              <Icon name="search" size={14} />
              <input
                ref={searchRef}
                value={quickQ}
                onChange={(e) => setQuickQ(e.target.value)}
                placeholder="快速搜索热点、主题或来源…"
                aria-label="全局快速搜索"
              />
              <kbd>⌘K</kbd>
            </form>
          </div>
          <div className="topbar-right">
            <span>{today}</span>
            <NavLink to="/settings" className={`key-chip ${adminConfigured ? 'ok' : ''}`}>
              <span className="dot" />
              <span>{adminConfigured ? '已启用密钥保护' : '本地个人模式'}</span>
            </NavLink>
          </div>
        </div>
        <main>
          <Outlet />
        </main>
      </div>
      <AuthWall />
    </div>
  )
}

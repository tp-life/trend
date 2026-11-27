import { useEffect, useState } from 'react'
import { NavLink, Outlet, useLocation } from 'react-router-dom'
import { CONFIG_CHANGED_EVENT, getConfig } from '../lib/api'
import { Icon, type IconName } from './common'
import { AuthWall } from './AuthWall'

const NAV: Array<{ to: string; label: string; icon: IconName; exact?: boolean }> = [
  { to: '/', label: '总览', icon: 'dashboard', exact: true },
  { to: '/events', label: '热点雷达', icon: 'radar' },
  { to: '/opportunities', label: '机会发现', icon: 'target' },
  { to: '/reviews', label: '人工审核', icon: 'review' },
  { to: '/reports', label: '报告', icon: 'report' },
  { to: '/sources', label: '数据源', icon: 'source' },
  { to: '/settings', label: '设置', icon: 'settings' },
]

const TITLES: Record<string, string> = {
  '/': '总览',
  '/events': '热点雷达',
  '/opportunities': '机会发现',
  '/reviews': '人工审核',
  '/reports': '报告',
  '/sources': '数据源',
  '/settings': '设置',
}

function titleFor(pathname: string): string {
  if (pathname.startsWith('/events/')) return '事件详情'
  if (pathname.startsWith('/opportunities/')) return '机会详情'
  return TITLES[pathname] || 'TrendRadar'
}

export function Layout() {
  const location = useLocation()
  const [adminConfigured, setAdminConfigured] = useState(!!getConfig().adminKey)
  const [today] = useState(() =>
    new Date().toLocaleDateString('zh-CN', {
      year: 'numeric',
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

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <NavLink to="/" className="brand">
          <span className="brand-mark" />
          <span>
            <span className="brand-name">TrendRadar</span>
            <span className="brand-tag" style={{ display: 'block' }}>
              Hotspot intelligence
            </span>
          </span>
        </NavLink>
        <nav className="nav-group" aria-label="主导航">
          <div className="nav-label">Workspace</div>
          {NAV.map((item) => (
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
        <div className="sidebar-foot">
          <div>个人热点情报工作台</div>
          <div>趋势信号不是预测，机会均为假设。</div>
          <div style={{ marginTop: 6 }}>
            <NavLink to="/settings">密钥与 API 设置</NavLink>
          </div>
        </div>
      </aside>

      <div className="main-wrap">
        <div className="topbar">
          <div className="topbar-title">{titleFor(location.pathname)}</div>
          <div className="topbar-right">
            <span>{today}</span>
            <NavLink to="/settings" className={`key-chip ${adminConfigured ? 'ok' : ''}`}>
              <span className="dot" />
              <span className="text">{adminConfigured ? '管理员密钥已配置' : '管理员密钥未配置'}</span>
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

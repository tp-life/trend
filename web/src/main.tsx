import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { App } from './App'
import './styles.css'

try {
  const q = new URLSearchParams(window.location.search).get('theme')
  const stored = localStorage.getItem('trendradar.theme')
  const theme = q === 'dark' || q === 'light' ? q : stored === 'dark' || stored === 'light' ? stored : 'light'
  document.documentElement.setAttribute('data-theme', theme)
} catch {
  // ignore storage/URL errors
}

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <App />
  </StrictMode>,
)

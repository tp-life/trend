import { defineConfig, loadEnv } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig(({ mode }) => {
  const rootEnv = loadEnv(mode, '..', '')
  const localEnv = loadEnv(mode, '.', '')
  const addr = localEnv.TRENDRADAR_HTTP_ADDR || rootEnv.TRENDRADAR_HTTP_ADDR || ':8080'
  const port = addr.indexOf(':') !== -1 ? addr.slice(addr.lastIndexOf(':') + 1) : '8080'
  const target =
    localEnv.TRENDRADAR_API_PROXY ||
    rootEnv.TRENDRADAR_API_PROXY ||
    `http://127.0.0.1:${port || '8080'}`
  return {
    plugins: [react()],
    server: {
      port: 5173,
      proxy: {
        '/api': { target, changeOrigin: true },
        '/healthz': { target, changeOrigin: true },
      },
    },
    build: {
      outDir: 'dist',
      sourcemap: false,
      chunkSizeWarningLimit: 600,
      rollupOptions: {
        output: {
          manualChunks(id) {
            if (id.indexOf('node_modules') === -1) return undefined
            if (id.indexOf('echarts') !== -1 || id.indexOf('zrender') !== -1) return 'charts'
            if (id.indexOf('marked') !== -1 || id.indexOf('dompurify') !== -1) return 'markdown'
            if (id.indexOf('react') !== -1) return 'vendor'
            return undefined
          },
        },
      },
    },
  }
})

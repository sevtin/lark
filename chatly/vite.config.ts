import { defineConfig, loadEnv } from 'vite'
import vue from '@vitejs/plugin-vue'
import { Agent as HttpAgent } from 'node:http'
import { Agent as HttpsAgent } from 'node:https'
export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), '')
  const target = env.API_PROXY_TARGET || 'http://127.0.0.1:8080'
  const Agent = target.startsWith('https:') ? HttpsAgent : HttpAgent
  // 保留整个有界连接池，避免并发请求批量完成时关闭多余连接并反复重建。
  const proxyMaxSockets = 200
  const agent = new Agent({ keepAlive: true, maxSockets: proxyMaxSockets, maxFreeSockets: proxyMaxSockets })
  return {
    plugins: [vue()],
    server: {
      port: 5173,
      proxy: {
        ...Object.fromEntries(
          ['/api', '/open', '/healthz'].map((path) => [
            path,
            { target, changeOrigin: true, agent },
          ]),
        ),
        '/ws': {
          target: env.WS_PROXY_TARGET || 'ws://127.0.0.1:8082',
          ws: true,
          changeOrigin: true,
          rewriteWsOrigin: true,
        },
      },
    },
    build: {
      rollupOptions: {
        output: {
          manualChunks(id) {
            if (!id.includes('/node_modules/')) return
            if (/\/node_modules\/(?:@vue\/|vue\/)/.test(id)) return 'vue'
            if (id.includes('/naive-ui/')) return 'naive-ui'
            if (id.includes('/@lucide/')) return 'icons'
            return 'vendor'
          },
        },
      },
    },
  }
})

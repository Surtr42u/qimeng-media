import path from 'node:path'
import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { VitePWA } from 'vite-plugin-pwa'

// 开发代理目标：Go 服务端默认监听端口（docs/PROJECT_PLAN.md / server config 默认 :8420）。
// 隔离调试实例可用 QIMENG_DEV_PROXY_TARGET 覆盖（值形如 http://127.0.0.1:<port>，
// 指向自起的合成测试库实例），未设置时行为与旧配置完全一致；仅 dev server 生效，不进生产构建。
const DEV_SERVER_PORT = 8420
const PROXY_TARGET = process.env.QIMENG_DEV_PROXY_TARGET ?? `http://127.0.0.1:${DEV_SERVER_PORT}`

// https://vite.dev/config/
export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    VitePWA({
      // 自动更新：SW 有新版本时后台下载并立即接管，无需用户确认。
      // 选择 autoUpdate 的原因：媒体库是个人使用场景，追求"升级无感"，
      // notifyUpdate（提示更新）会打断浏览体验。
      registerType: 'autoUpdate',
      // devOptions.enabled 会在 dev 模式下也注册 SW，便于真机验证 PWA 行为；
      // 代价是 dev 下缓存干扰——只在需要验证时打开，日常开发保持 false。
      devOptions: { enabled: false },
      manifest: {
        // 产品名用正式中文名（仓库 README.md 标题「绮梦影库·NAS 多端版」）
        name: '绮梦影库',
        short_name: '绮梦影库',
        description: 'NAS 多端媒体库 Web 客户端：媒体全存 NAS，多设备访问',
        lang: 'zh-CN',
        // theme_color/background_color 只接受具体色值（PWA 规范），不能写 CSS var()。
        // 取 tokens.css 画布 --qm-bg 的 hex 形态（ADR-0031 暗色优先：manifest 底随暗色画布；
        // 与 index.html 内联脚本 / lib/theme.ts THEME_COLOR 三处双写，改动须同步）。
        theme_color: '#111216',
        background_color: '#111216',
        display: 'standalone',
        start_url: '/',
        icons: [
          { src: '/pwa-192x192.png', sizes: '192x192', type: 'image/png' },
          { src: '/pwa-512x512.png', sizes: '512x512', type: 'image/png' },
          {
            src: '/maskable-icon-512x512.png',
            sizes: '512x512',
            type: 'image/png',
            purpose: 'maskable',
          },
          { src: '/apple-touch-icon-180x180.png', sizes: '180x180', type: 'image/png' },
        ],
      },
      workbox: {
        // SPA 导航回退：任意客户端路由（如 /all）离线刷新时回退到 index.html 让路由接管
        navigateFallback: '/index.html',
        // 排除需要走后端的导航路径：/api（JSON API）、/media（签名媒体直链，本身就是
        // 一次性签名 URL，且原件体积大，不进导航回退）、/_debug（服务端调试页）
        navigateFallbackDenylist: [/^\/api\//, /^\/media\//, /^\/_debug\//],
        // 仅预缓存 UI 壳资源与 assets/ 下的 UI 字体（Geist），排除 public/fonts/ 4.2MB 字幕字体
        globPatterns: ['**/*.{js,css,html,svg,png,ico}', 'assets/*.woff2'],
        runtimeCaching: [
          {
            // 外挂字幕随包字体按需加载后长期缓存（1 年），避免冷启预缓存拖慢首屏
            urlPattern: ({ url }) => url.pathname.startsWith('/fonts/'),
            handler: 'CacheFirst',
            options: {
              cacheName: 'qimeng-fonts',
              cacheableResponse: { statuses: [200] },
              expiration: {
                maxEntries: 16,
                maxAgeSeconds: 365 * 24 * 60 * 60,
              },
            },
          },
          {
            // 仅对带版本指纹 ?v= 的不可变缩略图（/media/thumb/）启用有界 CacheFirst 缓存（对齐 ADR-0040）；严禁缓存 /media/orig/ 原件直链
            urlPattern: ({ url }) =>
              url.pathname.startsWith('/media/thumb/') && url.searchParams.has('v'),
            handler: 'CacheFirst',
            options: {
              cacheName: 'qimeng-thumbs',
              cacheableResponse: { statuses: [200] },
              expiration: {
                maxEntries: 500,
                maxAgeSeconds: 30 * 24 * 60 * 60,
                purgeOnQuotaError: true,
              },
            },
          },
        ],
      },
    }),
  ],
  build: {
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            {
              name: 'vendor-react',
              test: /[\\/]node_modules[\\/](?:react-router|react-dom|react|scheduler)[\\/]/,
              priority: 40,
            },
            {
              name: 'vendor-artplayer',
              test: /[\\/]node_modules[\\/]artplayer[\\/]/,
              priority: 30,
            },
            {
              name: 'vendor-assjs',
              test: /[\\/]node_modules[\\/]assjs[\\/]/,
              priority: 30,
            },
            {
              name: 'vendor-recharts',
              test: /[\\/]node_modules[\\/](?:recharts|d3-[^\\/]+)[\\/]/,
              priority: 25,
            },
            {
              name: 'vendor-query',
              test: /[\\/]node_modules[\\/]@tanstack[\\/]react-query[\\/]/,
              priority: 20,
            },
            {
              name: 'vendor-ui',
              test: /[\\/]node_modules[\\/](?:radix-ui|lucide-react)[\\/]/,
              priority: 20,
            },
          ],
        },
      },
    },
  },
  resolve: {
    alias: {
      // @ 指向 src/：shadcn/ui 生成组件统一用 @/components/ui/... 导入，与 tsconfig paths 保持一致
      // 用 import.meta.dirname 而非 __dirname：ESM 下标准写法，Vite 8 原生配置加载器只认前者
      '@': path.join(import.meta.dirname, 'src'),
    },
  },
  server: {
    proxy: {
      // dev 时把 API/媒体/健康检查转发给本地 Go 服务端；生产由服务端托管 dist，同源无需代理
      '/api': { target: PROXY_TARGET, changeOrigin: true },
      '/media': { target: PROXY_TARGET, changeOrigin: true },
      '/healthz': { target: PROXY_TARGET, changeOrigin: true },
      '/readyz': { target: PROXY_TARGET, changeOrigin: true },
    },
  },
})

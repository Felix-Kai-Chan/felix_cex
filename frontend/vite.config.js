import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// 开发环境代理拆分（两个后端服务）：
//
// 1) Market Data Service（:8090，Binance 外部行情，默认不开启 CORS）
//    - /api/v1/market、/health、/ready、行情 WebSocket /ws/market
//
// 2) Trading API（:8080，FELIX 交易/账户后端，同样无 CORS）
//    - /api/v1/auth、/api/v1/orders、/api/v1/balance、/api/v1/trades、
//      /api/v1/ledger、/api/v1/depth，以及交易 WebSocket /ws
//
// 之所以按前缀拆分而不是统一代理 /api，是因为两个服务共用 /api/v1 前缀：
// 统一代理会让交易请求错误地打到行情服务（:8090）并返回 404。
// 更具体的前缀必须排在更宽泛的前缀之前。
export default defineConfig({
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      // ---- Market Data Service :8090 ----
      '/api/v1/market': {
        target: 'http://localhost:8090',
        changeOrigin: true,
      },
      '/ws/market': {
        target: 'http://localhost:8090',
        changeOrigin: true,
        ws: true,
      },
      '/health': {
        target: 'http://localhost:8090',
        changeOrigin: true,
      },
      '/ready': {
        target: 'http://localhost:8090',
        changeOrigin: true,
      },

      // ---- Trading API :8080 ----
      '/api/v1/auth': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      // 公共链配置（无需登录）：充值页据此获取收款地址、链 ID 与确认数。
      '/api/v1/public': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      // 账户钱包绑定与充值历史接口。
      '/api/v1/me': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      // Bot Center：真实 Bot 运行时状态与控制。
      '/api/v1/bots': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '/api/v1/bot-control': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      // Bot 管理端充值（POST /api/v1/admin/bots/:bot_id/fund）。
      // 必须显式列出：Vite 只对 GET/HEAD 做 SPA 回退，POST 到未代理的路径会被
      // 开发服务器直接回 404，请求根本到不了交易 API。
      '/api/v1/admin': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '/api/v1/orders': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '/api/v1/balance': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '/api/v1/trades': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '/api/v1/ledger': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      '/api/v1/depth': {
        target: 'http://localhost:8080',
        changeOrigin: true,
      },
      // 交易 WebSocket（本批前端尚未使用，仅保留必要代理配置）。
      '/ws': {
        target: 'http://localhost:8080',
        changeOrigin: true,
        ws: true,
      },
    },
  },
})

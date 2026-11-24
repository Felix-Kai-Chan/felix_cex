# FELIX CEX 前端功能说明

本文档按当前仓库中的 React 源码说明，不按一般交易所的习惯补充不存在的功能。前端入口是 `frontend/src/main.jsx`，`App` 登录成功后在同一个页面中保留 Exchange、Bot Center、Assets 三个页面，仅用 `hidden` 切换显示。

## 0. 先了解页面共同规则

- 登录后，交易 API 的请求都会自动带上 `Authorization: Bearer <token>`。令牌失效时 API 客户端清理会话并回到登录页。
- 当前交易品种固定为 `BTC/USDT`。行情服务使用 `BTCUSDT`，交易服务使用 `BTC/USDT`，前端在 `src/api/trade.js` 中显式转换。
- 前端金额和数量按十进制字符串传输，避免 JavaScript `Number` 的精度误差。
- 页面中真正可点击的导航、按钮和输入框会在下文标出；价格、盘口、K 线、余额和表格本身是展示区域，不是可编辑控件。
- `main.jsx` 使用 React StrictMode。它不会改变业务操作，但开发环境可能让组件 effect 先清理再重新挂载。

## 1. 登录与全局导航（进入三个页面前）

### 页面用途与布局

未登录时只显示登录表单；登录成功后顶部显示导航、当前账户、Binance 外部参考价和退出登录按钮。顶部导航来自 `App.jsx` 的三个固定项：交易、Bot Center、资产。

| 控件 | 位置与操作 | 前端函数 / API | 结果与失败表现 |
|---|---|---|---|
| 账户输入框 | 登录页，输入后端配置的 `DEMO_USER_ID` | React `setUsername`；提交时 `login` | 不会在浏览器校验账户是否正确；服务端不匹配时显示后端错误 |
| 密码输入框 | 登录页，输入密码 | React `setPassword`；提交时 `login` | 密码不会显示；登录失败显示“登录失败”或服务端错误 |
| 登录 | 登录页提交按钮 | `Login.handleSubmit` → `login` → `POST /api/v1/auth/login` → `AuthHandler.Login` | 成功保存会话并进入交易页；未配置认证时服务端返回“认证未配置，无法登录” |
| 交易 / Bot Center / 资产 | 顶部导航 | `TopBar` 的 `onNavigate`，只更新 `App` 的 `page` 状态 | 这是纯 UI 页面切换，不请求控制 API，不改变交易状态 |
| 退出登录 | 顶部右侧 | `App.handleLogout` → `clearSession` | 清除本地会话，回到登录页；不会撤单、停止 Bot 或改变余额 |

### 登录失败的提示规则（重要）

登录页的错误提示来自 `err.message`，各类失败的语义严格区分：

| 情况 | 触发位置 | 用户看到的提示 | 会话处理 |
|---|---|---|---|
| 用户名或密码错误（登录接口 401） | `trade.js` `request()` 中 `auth:false` 分支 | 后端原文「用户名或密码错误」 | **不清理**任何已有会话、**不广播** `UNAUTHORIZED_EVENT` |
| 已登录状态下受保护接口 401 | `trade.js` `request()` 的受保护分支 | 「登录已过期，请重新登录」 | 清理 `felix.auth.*` 并广播 `UNAUTHORIZED_EVENT`，App 回到登录页 |
| 403 无权限 / 5xx | `extractError()` | 后端返回的原始错误信息 | 会话保留，不会被误判为令牌过期 |
| 网络不可达 | `fetch` 抛错 | 「无法连接交易服务」 | 会话保留 |
| 浏览器无法写入登录态 | `session.js` `saveSession()` 抛 `SessionStorageError` | 「浏览器无法保存登录状态，请检查浏览器存储设置后重试」 | 清理本次写了一半的会话，登录判定为失败，不会进入交易页 |

因此「登录已过期，请重新登录」只可能来自**已登录请求**的 401，不会再因为登录本身密码错误而误报。

### 登录态的存储与恢复

- 存储在 `localStorage`：`felix.auth.token`、`felix.auth.user_id`、`felix.auth.expires_at`（不保存密码）。
- `saveSession()` 写入后**回读校验**：任一路径失败都会抛 `SessionStorageError`（`storage_unavailable` / `storage_write_failed` / `storage_verification_failed`），并清掉半截会话，避免“界面显示登录成功但刷新后丢失”。
- `loadSession()` 会清理三类无效会话：缺 `token`、缺 `user_id`、`expires_at` 已过期；因此过期会话不会继续发起受保护请求。
- 刷新页面时 `App` 用 `useState(() => loadSession())` 一次性恢复；恢复成功直接进入 Exchange，无需重新登录。
- 退出登录 `clearSession()` 会同时删除上述三个 key。
- 令牌失效的广播监听在 `App` 的 `useEffect` 中注册并在卸载时移除，StrictMode 下重复挂载不会产生重复请求或重复清理。

顶部账户和外部参考价只是展示：`TopBar` 用 `GET /api/v1/market/ticker?symbol=BTCUSDT` 初始加载，并订阅行情 WebSocket `/ws/market` 的 `ticker@BTCUSDT`；行情服务由 Market Data Service 的 ticker 路由和公共 WS 提供。

---

# 2. Exchange（交易页面）

## 2.1 页面布局

`Exchange.jsx` 分成三列：

1. 左列：外部 Binance 盘口、外部 Binance 最近成交。
2. 中列：外部 Binance K 线、当前登录用户余额条、订单/成交标签页。
3. 右列：真实 FELIX 内部撮合下单面板。

因此左列行情不能被理解成 FELIX 的内部订单簿。真正决定 FELIX 订单能否成交的是 API 内部 Engine 的 `BTC/USDT` 订单簿；内部盘口通过交易 API 的 `GET /api/v1/depth` 暴露，但当前 Exchange 页面没有展示这个内部盘口组件。

## 2.2 市场展示区域与控件清单

| 区域 / 控件 | 是否可操作 | 数据来源、函数和 API | 实际含义与失败状态 |
|---|---|---|---|
| BTC/USDT 交易对标题 | 否 | `MarketHeader` 固定 `BTCUSDT`；`getTicker` → `GET /api/v1/market/ticker?symbol=BTCUSDT` | 当前版本没有交易对下拉选择，也没有切换品种功能；标题和交易 API 品种固定为 BTC/USDT |
| 外部参考价、24h 涨跌、最高、最低、成交量、成交额 | 否 | `MarketHeader.acceptTicker`；REST 初始值 + `/ws/market` 的 `ticker@BTCUSDT` | Binance 公共行情展示；WS 实时则显示“实时行情”，断开显示“连接断开”，REST 失败显示“行情不可用”或占位符 |
| 外部市场盘口 | 否（盘口行没有点击事件） | `OrderBook` → `getDepth` → `GET /api/v1/market/depth?symbol=BTCUSDT&limit=12`；同时订阅 `depth@BTCUSDT` | 展示 Binance 12 档 bids/asks、累计数量和外部买一/卖一；没有把价格回填到订单框的点击功能 |
| 外部市场最近成交 | 否 | `RecentTrades` → `getAggTrades` → `GET /api/v1/market/aggTrades?symbol=BTCUSDT&limit=30`；订阅 `aggTrade@BTCUSDT` | 最多保留 30 条 Binance 聚合成交，按聚合成交 ID 去重；不是当前登录用户的成交记录 |
| K 线 `1m/5m/15m/1H/4H/1D` | 是，点击周期按钮 | `KLineChart.handleInterval` 设置周期 → `getKlines` → `GET /api/v1/market/klines?symbol=BTCUSDT&interval=<周期>&limit=500`；订阅 `kline_<周期>@BTCUSDT` | 只切换外部 Binance K 线周期并重新加载图表；加载中显示“历史加载中…”，失败显示错误；不会改变订单参数 |
| K 线拖拽、缩放、十字线 | 是图表交互 | `lightweight-charts` 内置行为，没有 FELIX API 控制请求 | 只改变浏览器内图表视图，不改变任何数据或订单 |
| 中间的外部买一/卖一 | 否 | `OrderBook` 的 depth 数据 | 只展示，不会自动填入下单价格；右侧下单面板的“买一/卖一”来自另一次 `bookTicker` 请求 |

行情 REST 和公共 WebSocket 由 Vite 代理到 `localhost:8090`。Market Data Service 从 Binance 公共 REST/WS 采集数据，保存到内存 Store，并通过自己的 REST/WS 对前端提供只读数据；它不参与 FELIX 撮合。

## 2.3 下单面板控件

右列标题会显示“BTC/USDT 买卖面板 · 真实下单 · 内部撮合”。

| 控件 | 用户操作 | 前端函数 / API | 后端逻辑、资产影响与失败表现 |
|---|---|---|---|
| 买入 / 卖出 | 点击切换方向 | `OrderPanel` 的 `setSide('buy'/'sell')` | 纯 UI 状态切换；同时改变“可用”资产、百分比计算和最终按钮文字。买入检查 USDT，卖出检查 BTC |
| LIMIT | 当前激活但禁用 | 无 API | 当前唯一可用订单类型，不能点击改变 |
| MARKET、IOC、FOK、GTD | 禁用按钮 | 无 API | 当前 UI 明确标注“后续批次实现”；不要把它们当作可下单功能。虽然后端服务代码支持部分类型，当前这个面板不会提交这些类型 |
| 价格输入框 | 输入正数，最多 2 位小数 | `setPriceInput`；提交前 `normalizeDecimal` | LIMIT 价格；空值、非正数或超过 2 位小数时显示“价格必须大于 0…”且下单按钮禁用。默认值只在首次获得外部 ticker 后填入 |
| 外部买一 / 卖一快捷价 | 点击“买一”或“卖一”文字 | `fillWith(bestBid/bestAsk)`；价格来自 `getBookTicker` → `GET /api/v1/market/bookTicker?symbol=BTCUSDT`，并订阅 `bookTicker@BTCUSDT` | 仅把 Binance 外部买一/卖一复制到价格输入框；这是参考价，不是内部 FELIX 成交保证。无数据时显示占位符 |
| 数量输入框 | 输入正数，最多 8 位小数 | `setAmountInput` | BTC 数量；格式不合法时显示数量错误，下单按钮禁用 |
| 25% / 50% / 75% / 100% | 点击仓位比例 | `applyPercent` | 按当前方向和余额计算数量：买入为 `USDT 可用 × 百分比 ÷ 价格`，卖出为 `BTC 可用 × 百分比`，结果截断到 8 位。余额/价格未准备好时显示“余额尚未加载完成”或“请先填写有效价格” |
| 可用 | 否 | `getBalances(['USDT','BTC'])` → `GET /api/v1/balance/<token user_id>/<asset>` | 买入显示 USDT 可用，卖出显示 BTC 可用。余额请求失败显示“余额加载失败” |
| 预估金额 | 否 | 前端 `mulDecimalStrings(priceInput, amountInput)` | 显示价格 × 数量的 USDT 名义金额；只用于提示和买入余额检查，不代表实际成交金额 |
| 买入 BTC / 卖出 BTC | 点击提交 | `handleSubmit` → `createOrder` → `POST /api/v1/orders` | 见下方完整下单流程；请求中固定 `symbol=BTC/USDT`、`order_type=LIMIT`、`time_in_force=GTC`，并发送十进制 `price`、`amount` 和客户端幂等 ID |
| 余额条 USDT/BTC 可用、冻结、合计 | 否 | `BalanceStrip` 每 10 秒调用 `getBalances`；下单/撤单后 `refreshKey` 立即触发一次加载 | 展示真实交易账户余额；没有刷新按钮。接口失败在 BTC 合计旁显示错误文本 |

### LIMIT 买单的真实流程

1. 浏览器先检查价格、数量精度和可用 USDT；买单名义金额是 `price × amount`。
2. `createOrder` 发送 `POST /api/v1/orders`，不发送前端自定义 `user_id`，身份由 Bearer token 决定。
3. `OrderHandler.CreateOrder` 验证 token 身份、交易对、十进制字段和订单类型，再调用 `OrderService.CreateOrder`。
4. `OrderService` 检查交易就绪门控和熔断器，创建 LIMIT/GTC 订单，并在同一业务事务中为买单冻结 `price × amount` 的 USDT。
5. 订单进入 FELIX 内部 Engine。若有相反方向价格足够的订单，撮合并产生成交；没有对手方时保持 `NEW`，有部分成交时为 `PARTIALLY_FILLED`。
6. 成交由结算逻辑把买方的 USDT 扣成成交额、把 BTC 加到买方；卖方方向则相反。未成交剩余部分仍然冻结。
7. 前端显示“订单已提交 … · 已挂单/部分成交/已全部成交”，并刷新余额和订单列表。提交成功不等于立即成交。

### LIMIT 卖单的差异

卖单冻结的是用户可用 BTC 数量，而不是 USDT。成交时 BTC 从卖方扣除，按实际成交价得到的 USDT 记入卖方；买卖双方必须在 FELIX 内部订单簿中形成可撮合关系。前端会在提交前用 BTC 可用余额做检查，后端仍会再次做权威检查。

### 为什么冻结资金

冻结表示“这部分余额已承诺给尚未完成的订单”，因此不能同时被另一笔订单使用。余额关系是 `total = available + frozen`。冻结不会凭空减少 total；它把 available 转到 frozen，并产生 `FREEZE` 流水。这样可以防止用户重复使用同一笔 USDT/BTC。

## 2.4 订单与成交标签页

标签页由 `OrdersTabs` 实现，没有独立刷新按钮，REST 轮询间隔为 4 秒。

| 控件 / 区域 | 操作 | 前端函数 / API | 含义、后端处理和失败表现 |
|---|---|---|---|
| 当前委托 | 点击标签 | `setTab('open')`；始终轮询 `listOrders({status:'NEW,PARTIALLY_FILLED',limit:100})` → `GET /api/v1/orders?status=NEW,PARTIALLY_FILLED&limit=100` | 只列未完成订单；标签括号数字是当前返回行数。加载失败显示“加载失败：…” |
| 当前委托中的撤单 | 点击某行“撤单” | `handleCancel` → `cancelOrder` → `DELETE /api/v1/orders/<order_id>` → `OrderHandler.CancelOrder` → `OrderService.CancelOrder` | 后端确认归属、状态和内部订单簿后撤销订单，并释放未成交部分冻结资金；成功提示“订单已撤销”，失败保留服务端原因（例如订单已成交、订单不存在） |
| 历史订单 | 点击标签 | `setTab('history')`；仅该标签激活时轮询 `listOrders({limit:100})` → `GET /api/v1/orders?limit=100` | 展示所有状态，包括 NEW、PARTIALLY_FILLED、FILLED、CANCELED、EXPIRED；没有撤单按钮，不会把点击标签误当作后端操作 |
| 成交记录 | 点击标签 | `setTab('trades')`；仅该标签激活时轮询 `listTrades({limit:100})` → `GET /api/v1/trades?limit=100` | 只展示已发生的个人成交明细：成交号、关联订单号、方向、实际成交价和数量；没有操作按钮 |
| 表格状态/错误提示 | 否 | 组件状态 `loading/error/actionError/actionOk` | 空数据显示暂无记录；请求失败显示加载失败；撤单进行中按钮显示“撤销中…”并禁用 |

后端订单 Handler 将当前 token 的 user_id 作为查询条件，不能通过 URL 或请求体越权读取其他用户订单。订单查询和成交查询是 REST 轮询，不依赖私有 WS 的成交推送。

撤单释放资金的具体业务含义：未成交的买单释放剩余冻结 USDT，未成交的卖单释放剩余冻结 BTC；已成交部分不会被“撤回”，因为它已经按成交结算。后端会记录 `UNFREEZE` 流水；LIMIT GTC 完全成交价差释放等特殊结算还可能有 `PRICE_IMPROVEMENT` 记录。

## 2.5 私有 WebSocket 和自动刷新

Exchange 订阅 `tradeWS`。前端连接 `/ws?token=<token>`，后端在升级连接前验证 HMAC token。当前私有 WS 只把后端明确的 `order` 事件作为“订单变化”信号，收到后触发余额和组件刷新；前端注释已明确说明成交/部分成交仍由 4 秒 REST 轮询保证。没有把公共 `trade` 消息误认为当前用户成交。

## 2.6 常见问题

- **为什么外部盘口有价格，但我的订单不成交？** 外部盘口是 Binance 数据；FELIX 只撮合项目内部用户订单。需要内部相反方向订单。
- **为什么下单按钮灰色？** 可能是余额尚未加载、字段格式不合规、余额不足或正在提交。
- **为什么历史订单能看到 NEW？** 历史标签查询所有状态，当前委托标签才只筛 NEW/ PARTIALLY_FILLED。
- **为什么页面没有交易对选择或市场单？** 当前源码把交易对固定为 BTC/USDT，面板只实现 LIMIT + GTC。

---

# 3. BotCenter（机器人管理页面）

## 3.1 角色和真实身份

后端 `bot.DefaultConfigs()` 默认创建三个 Bot：

| 页面名称 | id / role | 默认 user_id | 策略 |
|---|---|---|---|
| Maker Bot | `maker` / `maker` | `bot_maker`（可由 `BOT_MAKER_USER_ID` 覆盖） | 在内部盘口两侧放被动 LIMIT/GTC 订单 |
| Taker Bot A | `taker-a` / `taker_buy` | `bot_taker_a`（可由 `BOT_TAKER_A_USER_ID` 覆盖） | 主动买入，跨越内部卖一 |
| Taker Bot B | `taker-b` / `taker_sell` | `bot_taker_b`（可由 `BOT_TAKER_B_USER_ID` 覆盖） | 主动卖出，跨越内部买一 |

三个 user_id 不同，是为了使订单属于不同账户，撮合时形成真实的跨账户买卖，而不是同一账户自成交。Bot 不直接改数据库来制造订单：`cmd/api/main.go` 给每个 Bot 创建带独立身份 token 的 HTTP Gateway，策略通过正常认证 API 请求 API；API 再经过 Handler、OrderService、Engine 和资金事务。只有可选的 `AutoFund` 资金准备函数直接调用 BalanceRepo 写入演示入账，默认关闭，见下文。

## 3.2 页面控件和状态

| 控件 / 展示 | 操作或来源 | API / 后端处理 | 结果和失败表现 |
|---|---|---|---|
| 启动 | 点击单个 Bot 的“启动” | `startBot(id)` → `POST /api/v1/bots/<id>/start` → `BotHandler.Start` → `Manager.Start` | 仅 stopped/error 且未全局 halt 时可用；启动策略 goroutine。重复启动返回冲突错误并显示“操作失败” |
| 暂停 | 点击运行中的“暂停” | `pauseBot` → `POST /api/v1/bots/<id>/pause` → `Manager.Pause` | 只将策略状态改为 paused，不撤单；已有订单仍留在内部订单簿。非 running 时按钮禁用 |
| 恢复 | 点击 paused Bot 的“恢复” | `resumeBot` → `POST /api/v1/bots/<id>/resume` → `Manager.Resume` | 恢复策略轮询；不会重新创建历史订单。非 paused 时禁用 |
| 停止 | 点击单个 Bot 的“停止” | `stopBot` → `POST /api/v1/bots/<id>/stop` → `Manager.Stop` → `Bot.Stop` | 取消运行循环，然后按 `CancelOnStop=true` 查询并撤销该 Bot 账户的活动订单，再刷新状态和余额。成功后为 stopped |
| 全局紧急停止 | 页面右上角 | `stopAllBots` → `POST /api/v1/bot-control/stop-all` → `Manager.StopAll` | 停止全部 Bot、清理未完成订单并设置全局 halted；所有启动请求被拒绝 |
| 解除紧急停止 | 只有 halted 时显示 | `clearHalt` → `POST /api/v1/bot-control/clear-halt` → `Manager.ClearHalt` | 仅解除启动门禁，不自动启动任何 Bot；页面重新显示可启动状态 |
| 状态徽章 | 否 | `GET /api/v1/bots` → `BotHandler.List` | `running/paused/stopped/starting/stopping/error` 来自后端真实快照，不是浏览器本地猜测 |
| 活动订单 | 否 | Bot 快照 `active_orders` | 当前 Bot 账户的活动订单方向、价格、剩余量、状态；是展示区域，没有逐单撤销按钮 |
| 成交次数、成交数量、成交额 | 否 | `fills`、`filled_base`、`filled_quote` | Bot 自本次启动以来从成交历史统计的次数、BTC 数量、USDT 金额；重启后该轮运行计数重新开始 |
| USDT/BTC 可用和冻结 | 否 | 快照 `balances`，来自 Bot Gateway 查询交易 API | 真实账户余额；用于观察资金是否被活动订单冻结 |
| 已下单/已撤单、最近心跳 | 否 | `orders_placed`、`orders_canceled`、`last_tick` | 运行指标，不是操作按钮 |
| 最近运行日志、最近错误 | 否 | 快照 `logs`、`last_error` | 策略和 API 错误的可读信息；例如无对手盘、余额不足、连续 API 失败自动暂停 |

按钮操作成功或失败后，`BotCenter.runAction` 设置消息并使 `refreshKey` 增加；列表每 4 秒自动调用一次 `listBots`，所以即使策略在后台成交，状态也会被重新显示。前端没有手动刷新按钮。

## 3.3 三个策略的真实流程

### Maker

`strategy_maker.go` 的 `stepMaker` 先通过 Bot Gateway 查询 FELIX 内部 `GET /api/v1/depth`，选择内部买一/卖一用于被动性约束；参考价优先使用本 Bot 观察到的内部最近成交价，没有时使用配置 `reference_price`。它在参考价上下按 `maker_spread_bps` 计算目标买价和卖价：买价不能高于卖一，卖价不能低于买一，因此不会主动跨盘吃单。它检查活动订单数、持仓、余额、名义金额和风控后，以 LIMIT + GTC 下单；价格偏离目标的旧报价会被撤掉再重挂。

### Taker A

`strategy_taker.go` 的 `stepTakerBuy` 查询内部盘口，必须存在卖一。它以卖一价提交 LIMIT + IOC 买单，意图立即吃掉内部卖盘；没有内部卖盘就等待，不伪造成交。提交前还检查价格偏离、活动订单、USDT 可用余额、持仓和单笔金额上限。IOC 的未成交剩余不会长期挂在盘口中。

### Taker B

`stepTakerSell` 对称地查询内部买一，以买一价提交 LIMIT + IOC 卖单；必须有内部买盘，并检查 BTC 可用余额和风控。没有对手盘时等待。

## 3.4 Pause、Stop、Stop All 和重启

- **Pause** 是暂停策略循环，源码明确“不撤单”；旧活动订单仍可被内部撮合，因此冻结余额可能继续存在。
- **Stop** 是停止策略并清理活动订单。默认配置 `CancelOnStop=true`，Bot 先取消自己的活动订单，因而未成交冻结资金按正常撤单流程释放。
- **Stop All** 对三个 Bot 并行调用停止，设置持久存在于当前 API 进程内存中的全局 halted。解除 halt 不会自动恢复 Bot。
- API 进程重启时 Bot Manager 重新构造，三个 Bot 初始状态为 stopped；源码没有自动 start 逻辑，所以不会自动恢复运行。历史订单和账户余额在数据库中仍保留，但 Bot 策略需要用户再次点击启动。

配置项实际来自后端环境变量和快照中的 `limits`：`BOT_*_USER_ID`、`BOT_SYMBOL`、`BOT_AUTO_FUND`、`BOT_INITIAL_USDT`、`BOT_INITIAL_BTC`、`BOT_REFERENCE_PRICE`、`BOT_REFRESH_MS`，以及每个角色的最大订单金额、数量、活动订单数、最大持仓、价差、轮询间隔、撤单策略等。页面只展示 `limits` 返回的数据，没有配置编辑表单；不能在 Bot Center 里修改这些参数。

### 关于自动补资金

`BOT_AUTO_FUND` 为 true 时，Bot 启动前的 `ensureFunds` 才可能通过注入的 `BalanceRepo.AddBalanceWithRequestID` 给 Bot 账户写入 DEPOSIT 流水；它不是通过普通用户交易 API。当前安全运行脚本默认设置 `BOT_AUTO_FUND=0`，不会自动充值。若账户没有余额，Bot 会在日志中报告余额不足或无法继续，而不是由页面按钮隐式充值。

---

# 4. Assets（资产页面）

## 4.1 页面控件与展示区域

Assets 页面当前没有按钮、输入框、下拉框或手动刷新按钮。它挂载时加载一次，之后每 10 秒自动刷新；页面切换并不会新增一个刷新操作。

| 区域 | 是否可操作 | 数据来源与处理 | 业务含义 / 失败表现 |
|---|---|---|---|
| USDT 可用卡片 | 否 | `getBalances` → `GET /api/v1/balance/<user_id>/USDT` | 可以立即用于新的买单；不包含冻结部分 |
| USDT 合计卡片 | 否 | 同上 | `available + frozen` |
| BTC 可用卡片 | 否 | `GET /api/v1/balance/<user_id>/BTC` | 可以立即用于卖单 |
| 币种持仓表 | 否 | 同一批余额请求 | 展示 USDT、BTC 的 Available/Frozen/Total |
| 资金流水表 | 否 | `getLedger` → `GET /api/v1/ledger/<user_id>` | 按后端返回展示时间、类型、资产、变动、余额快照、冻结快照和关联 ID |
| 自动刷新状态 | 否 | `setInterval(load, 10000)`，请求防重入 | 不是按钮；加载失败显示“资产数据加载失败：…”；空数据显示暂无资金流水 |

请求使用当前登录 token 的 user_id。后端 `BalanceHandler.GetBalance` 和 `LedgerHandler.GetLedgerByUser` 都会验证路径 user_id 必须与 token 身份一致，不能通过改 URL 读取别人的资产。

## 4.2 Available / Frozen / Total

对每个资产都满足：

```text
Total = Available + Frozen
```

- `Available`：当前可以拿来下新订单或进行其他允许操作的余额。
- `Frozen`：已被未完成订单承诺，暂时不能再次使用的余额。
- `Total`：账户该资产总量，冻结只是在 available 与 frozen 之间转移，不是资产凭空消失。

LIMIT 买单通常冻结 USDT，LIMIT 卖单通常冻结 BTC。成交后，交易结算把双方资产按成交价变更；撤单或到期后，未成交部分的冻结被解冻。

## 4.3 流水类型与快照

源码和业务服务实际使用的常见类型包括：

- `DEPOSIT`：入账。安全的日常脚本不会自动调用充值接口；若后端启用了测试余额 API，必须由用户主动请求，而且脚本默认关闭 `ENABLE_TEST_BALANCE_API`。
- `FREEZE`：订单创建时锁定资金，通常关联 `order_id`。
- `TRADE`：成交结算产生的资产转移，通常关联订单和 `trade_id`；买方可能看到 USDT 减少、BTC 增加，卖方相反。
- `UNFREEZE`：撤单、到期或终态结算释放未成交冻结资金，可能关联订单、结算或 release ID。
- `PRICE_IMPROVEMENT`：源码中用于 BUY LIMIT GTC 完全成交后的价差释放等特殊释放记录，不应简单当作普通充值。

流水的 `amount` 是本次变动，`balance` 和 `frozen` 是写入该流水时的余额/冻结快照。因此 FREEZE 或 UNFREEZE 行可能看起来像“变动金额”和余额快照不完全同向：它们记录的是一次资金状态转换后的结果，不是单独保存一张新的余额表。最终余额查询仍以 Balance API 当前值为准，流水用于审计和理解变化。

## 4.4 常见问题

- **页面没有刷新按钮？** 当前源码没有提供；等待最多 10 秒的自动轮询，或切换页面后重新挂载。
- **Total 没有变化但 Available 变少？** 可能是订单冻结：资产仍在账户，只是从可用转为冻结。
- **看到 DEPOSIT 是否说明脚本偷偷充值？** 不一定，可能是历史人工/测试入账或 Bot 配置曾开启自动补资；本交付脚本默认 `BOT_AUTO_FUND=0` 且不调用充值接口。

---

# 5. API 总表

| 前端用途 | 方法与路径 | 后端处理 |
|---|---|---|
| 登录 | `POST /api/v1/auth/login` | `AuthHandler.Login` |
| 外部行情 | `GET /api/v1/market/ticker`、`bookTicker`、`klines`、`depth`、`aggTrades` | Market Data Service REST；数据来自 Binance 公共行情 |
| 外部行情 WS | `/ws/market` | Market Data Service 公共 WS |
| 内部深度（Bot 使用） | `GET /api/v1/depth` | `DepthHandler` 读取 FELIX Engine |
| 用户下单 | `POST /api/v1/orders` | `OrderHandler.CreateOrder` → `OrderService.CreateOrder` → Engine/资金结算 |
| 用户订单 | `GET /api/v1/orders` | `OrderHandler.GetOrders` → OrderService/TradeRepo |
| 用户撤单 | `DELETE /api/v1/orders/:id` | `OrderHandler.CancelOrder` → `OrderService.CancelOrder` |
| 用户成交 | `GET /api/v1/trades` | `OrderHandler.GetTrades` → TradeRepo |
| 用户余额 | `GET /api/v1/balance/:user_id/:asset` | `BalanceHandler.GetBalance` → BalanceRepo |
| 用户流水 | `GET /api/v1/ledger/:user_id` | `LedgerHandler.GetLedgerByUser` → LedgerRepo |
| Bot 状态/控制 | `GET /api/v1/bots`；`POST /api/v1/bots/:id/{start,pause,resume,stop}` | `BotHandler` → `bot.Manager` → Bot 策略 |
| Bot 全局控制 | `POST /api/v1/bot-control/stop-all`、`clear-halt` | `BotHandler` → `bot.Manager` |
| 私有订单事件 | `/ws?token=...` | `TradeWSHandler`；当前主要用于订单事件触发刷新 |

## 6. 一次推荐的学习操作

1. 登录后先观察 Exchange 的外部行情、K 线和外部盘口，记住它们不是内部撮合数据。
2. 查看 Assets 的 USDT/BTC 可用、冻结、合计。
3. 在下单面板手动填入价格和小数量，确认“预估金额”，提交一个 LIMIT 买单。
4. 在当前委托观察 NEW 和冻结余额变化；点击撤单，观察订单变 CANCELED、冻结恢复和 `UNFREEZE` 流水。
5. 如果有另一个账户或 Bot 提供内部对手单，再观察成交记录和 `TRADE` 流水。
6. 在 Bot Center 依次启动 Maker、Taker A/B，理解 Pause 不撤单、Stop 会清理订单；演示结束使用 Stop All 或单独 Stop。

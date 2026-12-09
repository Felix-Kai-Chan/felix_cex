# 🏛️ FELIX CEX

[English](README_EN.md)

[![点击观看演示视频](https://img.youtube.com/vi/NjU22IEWWLw/maxresdefault.jpg)](https://www.youtube.com/watch?v=NjU22IEWWLw)

> 💡 **提示**：如果上方封面无法点击，或下方播放器加载失败（网络限制），请直接点击 **[这里跳转至 YouTube 观看高清演示](https://www.youtube.com/watch?v=NjU22IEWWLw)**。

<div align="center">
  <iframe width="100%" height="450" src="https://www.youtube.com/embed/NjU22IEWWLw" title="FELIX CEX Demo" frameborder="0" allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture; web-share" allowfullscreen></iframe>
</div>

FELIX CEX 是一个个人自研的中心化交易所后端项目，重点实现交易撮合、订单生命周期管理、余额冻结与 Ledger 资金账本，以及基于区块链的充值和提款流程。

项目目前暂不具备上线生产级交易所的条件。文档中的功能、架构和技术描述均以当前实际代码实现为准，不夸大系统能力。所有项目截图均来自本地真实运行页面，未伪造交易、余额或链上记录。

---

## 1. 项目介绍

FELIX CEX 围绕“平台托管资金、客户绑定钱包、撮合成交后入账”的模型构建：

- **平台付款钱包**：固定为 Sepolia 测试网上的平台钱包（Account 1），提款由平台私钥签名发送，Gas 由平台承担；
- **客户钱包**：用户通过 MetaMask 签名绑定自己的 Sepolia 地址（如 Account 2），提款目标只能来自当前登录用户已绑定的钱包，前端连接地址不参与提款目标选择；
- **提款确认**：广播后等待 Sepolia 12 个区块确认，才将状态置为已完成；
- **资金核算**：下单冻结、成交解冻、Ledger 记录每一笔资金变动，幂等与广播未知态 fail-closed。

---

## 2. 项目功能

| 模块 | 说明 |
|------|------|
| 撮合引擎 | 限价簿（LIMIT/MARKET，TIF GTC/IOC/FOK），价格-时间优先，支持部分成交与全成交 |
| 订单管理 | 下单、撤单、查单、当前委托 / 历史订单 / 成交记录 |
| 余额与 Ledger | USDT/BTC/ETH 余额（可用 / 冻结 / 合计），资金流水账目 |
| 用户认证 | 演示账户登录 / 数据库用户注册，JWT 令牌保护受保护接口 |
| MetaMask 绑定 | EIP-191 签名挑战-响应，将 Sepolia 地址绑定到当前账户 |
| Sepolia 充值 | Indexer 扫描链上充值至统一收款地址，12 个确认后入账 |
| Sepolia 提款 | 平台钱包签名广播，Gas 由平台承担，12 个确认后完成 |
| 交易 Bot（辅助工具） | 提供多个独立 Bot 账户，使用 Maker / Taker 角色组合模拟不同用户之间的订单交互，辅助验证订单撮合、成交结算、订单状态变化及账户资金变化；用于本地开发、功能演示和测试辅助，不属于交易所核心业务服务 |
| 健康与就绪 | `/health` 存活探针、`/ready` 交易就绪探针 |

---

## 3. 项目截图

全部截图来自本地运行的真前端页面（Vite 开发服务器 5173 代理到 API 8080），使用统一窗口尺寸。登录态使用本地预览账号（零余额初始状态），因此资产与订单页面展示的是真实的空状态；`test_stress` 等真实账户的余额与流水截图可按需自行补充。

### 系统架构

![系统架构图](docs/assets/architecture.png)

### 页面截图

| 页面 | 说明 |
|------|------|
| ![交易终端](docs/assets/trading-terminal.png) | **交易终端**：外部参考价（Binance BTC/USDT）、实时盘口、K 线图、当前委托、成交记录 |
| ![订单管理](docs/assets/order-management.png) | **订单管理**：当前委托列表（订单号、方向、价格、数量、状态、撤单操作） |
| ![成交记录](docs/assets/trade-history.png) | **成交记录**：历史成交明细（成交号、订单号、方向、价格、数量、时间） |
| ![资产与资金流水](docs/assets/asset-ledger.png) | **资产与资金流水**：余额卡片（可用 / 冻结 / 合计）、币种持仓表、资金流水表 |
| ![钱包绑定](docs/assets/wallet-binding.png) | **钱包绑定**：充值页的 MetaMask 网络与钱包区块（Sepolia Testnet / Chain ID 11155111、未连接状态） |
| ![充值页面](docs/assets/deposit-page.png) | **充值页面**：统一 Sepolia 收款地址、12 区块确认说明、充值表单与充值历史 |
| ![提款页面](docs/assets/withdrawal-page.png) | **提款页面**：平台发送钱包、提款服务状态（已启用）、提款目标取自绑定钱包、提款历史 |

> 链上充值成功、提款成功、Etherscan 交易详情等截图因涉及真实交易与签名，未在此自动获取，留待手动补充。

---

## 4. 技术栈

- **后端**：Go 1.25，Gin Web 框架，GORM + MySQL（felix_demo 库），Redis（订单簿快照与 WAL），go-redis，Prometheus 客户端；`github.com/segmentio/kafka-go` 仅用于可选异步事件链路的 Outbox → Publisher → Kafka 投递（Consumer 目前仅记录日志）
- **前端**：React + Vite，原生 fetch 请求层，无框架状态库
- **区块链**：Sepolia 测试网（Chain ID 11155111），EIP-191 MetaMask 签名，Indexer 扫描链上充值
- **基础设施**（本地开发）：Docker 运行 MySQL（13306）、Redis（16379）；Kafka（外部监听 19092）与 API 网关（8081）为可选组件，仅在需要异步事件链路或网关功能时启动

---

## 5. 系统架构

系统分为前端、API 接入层、核心业务、市场数据、链上组件与数据持久化五层。

- **核心交易链路（实际运行路径）**：API → MySQL 事务（余额冻结、订单、Ledger、Outbox）→ 内存撮合 → MySQL 成交结算 → WebSocket
- **可选异步事件链路（不在核心链路上）**：`Outbox（MySQL）→ 独立 Publisher → Kafka → 独立 Consumer（幂等去重、目前仅记录日志）`

撮合、余额结算与 Ledger 记账全部在 API 单体内通过 MySQL 事务完成，**不依赖消息队列**；Kafka 未接入下单到成交的关键路径（详见 5.1 节）。

![系统架构图](docs/assets/architecture.png)

模块说明：

| 模块 | 作用 |
|------|------|
| 前端 | 用户交互界面，与 API 通信均为 JSON，受保护接口携带 JWT 令牌 |
| API 接入层 | Gin 路由分发，公开/受保护路由隔离，未注册路由统一返回 JSON，避免前端误将 404 文本解析为 JSON |
| 撮合引擎 | 内存限价簿，执行价格-时间优先匹配，输出成交与订单变更 |
| 订单与资金服务 | 下单/撤单、结算、余额冻结解冻、提款签名广播与确认轮询 |
| 市场数据 | Binance REST/WebSocket 行情，供前端显示外部参考价 |
| 链上组件 | Sepolia Indexer 扫描充值；提款由平台钱包私钥签名广播 |
| 数据持久化 | MySQL 存储订单、成交、余额、Ledger、钱包绑定、提款记录、outbox 事件 |
| 运行时状态 | Redis 存储订单簿快照与 WAL，重启时恢复订单簿 |

### 5.1 异步事件链路（可选，非核心交易链路）

完整链路（全文统一表述）：

```
Outbox（MySQL）→ 独立 Publisher → Kafka → 独立 Consumer（幂等去重、目前仅记录日志）
```

这条链路是真实实现且已有单元测试覆盖，但**不在当前核心交易链路上**，也不是 API 默认启动流程的一部分，因此不构成架构卖点。逐项事实如下：

1. **事件在事务内生成**：下单、撤单、成交等业务事件（`ORDER_CREATED` / `ORDER_CANCELLED` / `TRADE_FILLED`）写入 `outbox` 表，状态为 `PENDING`。
2. **与业务数据同一事务提交**：Outbox 记录和对应的业务数据（余额冻结、订单、成交、Ledger）在**同一个 MySQL 事务**中提交，保证两者原子一致。
3. **独立 Publisher 进程**：独立的 `cmd/outbox-publisher` 进程轮询 `PENDING` 记录，通过 `internal/mq.KafkaProducer.SendRaw` 投递到 `KAFKA_TOPIC`（默认 `cex.order.events`），成功后标记 `SENT`，失败标记 `FAILED`。
4. **独立 Consumer 进程**：独立的 `cmd/event-consumer` 进程以消费组 `cex-event-consumer` 消费 Kafka 消息，并通过 `consumed_events` 表做幂等去重。
5. **Consumer 仅记录日志**：`handleEvent` 当前只输出结构化日志，**没有实现**成交通知、风控、账户更新等任何后续业务处理。
6. **不在默认启动流程中**：`./dev.sh up` 不启动 Kafka、`outbox-publisher` 和 `event-consumer`；需要时用 `./dev.sh up --with-kafka`（仅 Kafka）或 `./dev.sh up --with-async`（Kafka + Outbox Publisher + Event Consumer）。
7. **不在核心业务链路中**：Kafka 未参与当前的下单、内存撮合、成交结算、余额冻结与 Ledger 记账，这些步骤全部在 API 单体内通过 MySQL 事务完成。
8. **不启动也不影响交易**：即使不启动 Kafka、Publisher 和 Consumer，核心交易业务仍可正常运行，只是 Outbox 事件可能停留在 `PENDING` 状态。

需要明确的是：这套实现**不等于** Kafka 驱动的交易架构、微服务架构，也不是已经投入运行的异步业务系统，只是核心链路之外的可选事件投递通道。

### 数据流向（示例）

- **下单**：前端 → API `/orders` → 撮合引擎匹配 → MySQL 写入订单与余额冻结 → Ledger 记账 → 通过 WebSocket 推送成交
- **充值**：用户向收款地址转账 → Indexer 扫描并确认（12 个区块） → MySQL 入账 + Ledger → 前端资产页刷新
- **提款**：前端 → `/me/withdrawals` → 冻结资金 → 平台私钥签名广播 → 12 个区块确认 → COMPLETED → Ledger 扣减并解冻
- **启动恢复**：MySQL 订单状态 + Redis WAL 快照重建订单簿 → 恢复检查通过后才开放交易
- **可选异步事件（不在核心链路）**：业务事件随事务写入 Outbox → 独立 Publisher 投递 Kafka → 独立 Consumer 用 `consumed_events` 幂等去重（目前仅记录日志）；不启动该链路不影响交易与资金入账

---

## 6. 撮合引擎

撮合引擎位于 `internal/engine`，每个交易对维护一份内存限价簿（买单按价格降序、卖单按价格升序，同价格按时间优先）：

1. 客户端下单（LIMIT 或 MARKET），API 层做精度与余额校验后提交给引擎；
2. 引擎按价格优先、时间优先匹配：买单价格 ≥ 最优卖价时成交，卖方优先队列按时间排队；
3. 成交生成 `Trade` 记录，双方订单状态更新（NEW / PARTIALLY_FILLED / FILLED / CANCELED / EXPIRED），冻结额度按实际成交量解冻；
4. MARKET 单按对手盘可用深度尽量成交，剩余部分视为已成交或按规则处理，不进入簿中挂起；
5. 支持 IOC（立即成交或撤销）与 FOK（立即全部成交或全部撤销）。

---

## 7. 订单生命周期

```
下单 → NEW（簿中挂单，冻结预计资金）
   ↓ 部分成交
PARTIALLY_FILLED（已成交部分解冻，剩余继续挂单）
   ↓ 剩余成交 / 撤单
FILLED / CANCELED / EXPIRED（终态）
```

- 终态订单不再参与撮合，Ledger 记录最终资金变化；
- 用户可撤销未成交订单，撤单后冻结额度全部解冻；
- 订单历史与成交历史通过 REST 接口分页查询，后端按令牌中的用户 ID 过滤，不接受前端任意传入 `user_id`。

---

## 8. 余额管理与 Ledger

余额采用定点整数存储（USDT 最多 10 位小数，BTC/ETH 最多 8 位），前后端均按字符串处理，避免浮点精度问题：

- **下单**：按预计最大需求冻结资金（`available` 减少，`frozen` 增加，`total` 不变）；
- **成交**：按实际成交量解冻，并计入成交方资金变动；
- **Ledger**：每一笔资金变动（下单冻结、成交入账、提款扣减、充值入账等）均写入流水表，包含时间、类型、资产、变动金额、余额快照与关联单据，支持审计与对账；
- 提款申请时先冻结提款金额，广播完成后按确认结果完成或解冻失败退款。

---

## 9. 用户注册与登录

- **演示账户**：后端通过 `DEMO_USER_ID` / `DEMO_USER_PASSWORD` 环境变量配置，用于本地开发登录；
- **普通用户**：可通过注册接口创建数据库用户，凭据由 `UserService` 管理；
- **登录**：验证凭据后签发 JWT（HMAC，由 `AUTH_TOKEN_SECRET` 签名，含过期时间），前端保存在 localStorage；
- 受保护接口通过认证中间件校验令牌，身份只来自令牌内容，令牌失效时前端收到 401 并回到登录界面；
- `AUTH_TOKEN_SECRET` 未配置时，登录不可用，受保护接口一律返回 401（不会静默放行）。

---

## 10. MetaMask 钱包绑定

用户在充值/提款页连接 MetaMask，绑定流程：

1. 前端向后端请求签名挑战（`/me/wallet/challenge`）；
2. MetaMask 签名挑战消息（EIP-191 `personal_sign`）；
3. 前端提交签名（`/me/wallet/bind`），后端验证签名与地址，将 Sepolia 地址绑定到当前登录账户；
4. 绑定成功后，该地址成为该账户的 ACTIVE Sepolia 钱包，可作为提款目标。

安全约束：

- 平台钱包地址（Account 1）不能绑定到普通用户账户，防止自我转账；
- MetaMask 当前连接地址**不参与**提款目标选择；提款目标只能来自当前登录账户已绑定的 Sepolia 钱包，前端不允许传入 `to_address` 决定目标；
- 未绑定钱包时，提款页面提示先在充值页完成签名绑定。

---

## 11. Sepolia ETH 充值

1. 用户向后端公开配置返回的统一 Sepolia 收款地址发送原生 ETH（Chain ID 11155111）；
2. `chain-indexer` 扫描 Sepolia 区块，识别发往收款地址的转账；
3. 充值记录先标记为待确认，等待 **12 个区块确认**后标记为已入账；
4. 入账后增加用户 ETH 可用余额，并写入 Ledger 资金流水；
5. 前端充值页展示统一收款地址、充值历史与确认数；充值状态以链上扫描与后端入账状态为准，MetaMask 返回交易哈希不代表已入账。

---

## 12. Sepolia ETH 提款

提款流程为平台托管模式，前端不决定目标地址，平台钱包承担 Gas：

1. 用户在提款页输入金额（最多 8 位小数，不超过可用余额），提交 `/api/v1/me/withdrawals`（幂等键可选）；
2. 后端校验：账户已绑定 Sepolia 钱包、余额充足、目标地址非平台钱包、提款服务已启用；
3. 提款服务用平台钱包（Account 1）私钥签名交易，目标地址取自当前用户绑定的 Sepolia 钱包，Gas 由平台承担；
4. 广播前资金已冻结；广播后进入 `BROADCAST` → `CONFIRMING`，等待 **12 个区块确认**；
5. 确认达标后置为 `COMPLETED`，Ledger 记录扣减，资金真正转出；
6. 若广播结果未知（`BROADCAST_UNKNOWN`），fail-closed：不直接退款，也不重复广播，按现有安全逻辑处理。

提款服务启用条件：`SEPOLIA_PRIVATE_KEY` 可解析，且推导地址与 `SEPOLIA_RECEIVE_ADDRESS` 一致（即平台钱包 Account 1）。私钥缺失、解析失败或地址不匹配时，提款服务保持关闭，公开配置接口会如实返回 `withdrawal_enabled: false` 与安全原因（不含私钥）。

---

## 13. 数据持久化与恢复

- **MySQL**：订单、成交、余额、Ledger、钱包绑定、提款记录、充值记录的真相来源；
- **Redis**：订单簿快照（Snapshotter）与写前日志（WAL），用于重启时快速恢复订单簿；
- **启动恢复**：结算恢复 → GTD 到期处理 → 订单簿 Load / WAL 重放 / MySQL 对账 → 启动状态检查全部通过后，AutoSave 与后台 Worker 才启动，交易门控最后才开放；
- 数据库固定为 `felix_demo`；历史库 `cex` 含既有资金数据，**绝不**因漏配 `MYSQL_DSN` 而被本进程读写；数据库迁移由迁移脚本管理，测试不执行 DDL。

---

## 14. 项目目录结构

```
cex-backend/
├── cmd/                    # 进程入口：api / chain-indexer / market-data / gateway / outbox-publisher / event-consumer / reconcile / demo-funding
├── internal/
│   ├── api/                # Gin 路由、Handler、中间件（认证）、Service（订单/提款/Bot/资金/Ledger）
│   ├── bot/                # 三个示例 Bot 运行时
│   ├── chain/              # Sepolia 配置与 Indexer 扫描
│   ├── engine/             # 撮合引擎（限价簿、匹配、快照/WAL/恢复）
│   ├── envload/            # .env.local 加载（仅填补未设置的键，不覆盖系统环境变量）
│   ├── evmsign/            # EIP-191 签名验证与私钥地址推导
│   ├── marketapi/ / marketdata/ / marketws/ / marketcache/  # 行情服务与缓存
│   ├── money/              # 定点金额换算
│   ├── persistence/        # GORM 模型与仓储（订单/余额/Ledger/提款/钱包绑定/充值）
│   └── websocket/          # Hub 与交易 WebSocket
├── frontend/
│   ├── src/
│   │   ├── pages/          # Exchange / Assets / Deposit / Withdraw / Login / Register / BotCenter
│   │   ├── api/            # 请求层（trade.js / deposit.js 等，安全 JSON 解析）
│   │   ├── components/     # OrderBook / KLineChart / OrdersTabs / WalletConnect 等
│   │   └── utils/          # 金额格式化、以太坊工具、提款门禁校验
│   └── vite.config.js      # /api 代理到 8080，行情代理到 8090
├── migrations/             # 数据库迁移脚本
├── test/                   # 测试入口与分类（run_all_tests.sh，默认仅跑无破坏性测试）
└── README.md / README_EN.md
```

---

## 15. 本地运行方式

### 前提

- 已安装 Docker 与 Docker Compose，用于启动 MySQL / Redis（Kafka 仅在需要异步事件链路时才需要）；
- 已安装 Go 1.25+ 与 Node.js（Vite）。

### 启动后端服务

```bash
# 1. 启动本地开发环境（MySQL 13306 / Redis 16379 / API 8080 / Market Data 8090 / 前端 5173）
./dev.sh up            # 或 ./start_local.sh

# 可选：API 网关（:8081）、Kafka、以及 Outbox Publisher + Event Consumer（异步事件链路，非核心路径）
./dev.sh up --with-gateway --with-async

# 2. 健康检查
curl http://localhost:8080/health   # {"status":"alive"}
curl http://localhost:8080/ready    # 交易就绪后返回 ready
```

### 启动前端

`./dev.sh up` 已会启动 Vite 前端（5173）。如单独启动：

```bash
cd frontend
npm install
npm run dev          # /api 代理到 8080，行情代理到 8090
```

浏览器打开 `http://localhost:5173`，使用配置好的演示账户登录即可进入交易终端。

### 环境变量说明

后端通过环境变量配置，敏感项不应写入代码：

- `MYSQL_DSN`（默认 `felix_demo` 库，绝不回退到历史库 `cex`）
- `SEPOLIA_PRIVATE_KEY`、`SEPOLIA_RECEIVE_ADDRESS`、`SEPOLIA_RPC_URL`（提款签名与收款）
- `AUTH_TOKEN_SECRET`、`DEMO_USER_ID`、`DEMO_USER_PASSWORD`

启动时会自动加载项目根目录 `.env.local`，仅填补尚未设置的键；系统环境变量优先，`.env.local` 不会被意外覆盖。若二进制不在项目根目录运行，可用 `FELIX_ENV_FILE` 显式指定配置文件路径。

> `.env.local` 是本地敏感文件，已加入 `.gitignore`，**不要提交到 Git**。

---

## 16. 测试说明

### 测试范围

- **Go 单元测试**：91 个测试文件，覆盖撮合引擎、订单状态流转、余额冻结解冻、Ledger 幂等、钱包签名地址校验、提款目标选择（目标始终为绑定钱包，不受 MetaMask 连接地址影响）、公开配置字段白名单、`.env.local` 加载、提款服务启用/关闭原因等；
- **前端单元测试**：12 个测试文件，168 个测试用例全部通过，覆盖金额格式化、提款门禁（地址未配置 vs 提款服务关闭区分）、请求层非 JSON 响应处理（404 text/plain、HTML、空响应不会被误判为正常 JSON）、401/503 状态码保留等。

### 运行方式

```bash
# 后端全部包（数据库集成测试未设置 TEST_MYSQL_DSN 时自动跳过，不连接旧库）
go test ./... -count=1
go build ./...

# 前端测试与构建
cd frontend
npm test           # 168 pass, 0 fail
npm run build
```

统一测试入口 `./test/run_all_tests.sh` 默认只运行无破坏性的单元测试与前端构建；数据库集成测试仅在显式设置 `TEST_MYSQL_DSN`（隔离库，库名需通过校验，拒绝 `cex` / `felix_demo`）时运行，绝不自动回退到 `felix_demo` 库；`test/legacy/dangerous/` 下的历史危险脚本不被默认入口调用。

> 去年此前完成的真实 Sepolia 提款已在 `test_stress` 账户上验证（平台钱包 Account 1 付款，用户钱包 Account 2 收款，12 区块确认后成功）。本 README 截图来自本地预览账号的零余额初始页面，真实余额与链上记录的截图可按需手动补充，不再重复发送链上交易。

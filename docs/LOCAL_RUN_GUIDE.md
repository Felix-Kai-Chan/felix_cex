# FELIX CEX 本地日常演示运行指南

项目根目录的 `dev.sh` 是日常演示的唯一入口。它只管理自己启动的进程和本项目明确启动的容器，不接管已经存在的 API、Market Data、Vite 或其他项目容器。

## 1. 默认启动什么

执行：

```bash
./dev.sh up
```

默认启动并按依赖等待：

| 服务 | 作用 | 启动方式 | 端口 / 检查 |
|---|---|---|---|
| MySQL | 交易订单、余额、流水等持久化 | `docker compose up -d mysql` | 宿主机 `13306`，Compose healthcheck |
| Redis | FELIX 订单簿快照/WAL 相关状态；行情服务也可使用 Redis DB1 缓存 | `docker compose up -d redis` | 宿主机 `16379`，Compose healthcheck |
| API | 登录、余额、流水、订单、撮合、Bot 控制 | 编译并运行 `cmd/api` | `8080`；`/health` 存活，`/ready` 交易就绪 |
| Market Data | 采集 Binance 公共行情并提供 REST/WS | 编译并运行 `cmd/market-data` | `8090`；`/health` 存活，`/ready` 有可用行情 |
| Frontend | React/Vite 页面和开发代理 | `frontend/node_modules` 中的 Vite | `5173`；访问根路径 |

Vite 代理会把交易请求送到 `:8080`，把 `/api/v1/market`、行情 `/ready`、`/health` 和 `/ws/market` 送到 `:8090`。因此浏览器直接打开 `http://localhost:5173/` 即可，不需要 Gateway。

### 为什么默认不启动 Kafka

API 的下单流程把事件写入 MySQL outbox 表；`cmd/api` 本身没有 Kafka broker 客户端连接，Kafka 不是日常下单、查询余额或前端行情显示的强制依赖。Market Data 的 Redis Writer 是惰性使用，Redis 仍按 API 的真实启动依赖启动，但 Kafka 不在日常交易演示路径中。

### 为什么默认不启动 Gateway

Gateway 是 `cmd/gateway` 提供的限流和反向代理，监听 `8081`，反代到 API。当前 `frontend/vite.config.js` 明确直连 `8080` 和 `8090`，所以 Gateway 不在当前演示链路中。要单独验证 Gateway：

```bash
./dev.sh up --with-gateway
```

### Reconcile 不是常驻服务

`cmd/reconcile` 是一次性、只读的账户级资金对账 CLI，不应由 `dev.sh up` 放到后台常驻：

```bash
go run ./cmd/reconcile
# 或只检查一个账户
go run ./cmd/reconcile -user <user_id>
```

源码说明它不会建表、迁移或修改余额、订单、流水、结算状态。

## 2. 第一次启动前准备

### 必需的软件

- Docker Desktop 已运行，并支持 `docker compose`。
- Go 工具链可用，仓库的 Go 依赖可下载。
- Node.js/npm 可用。
- 前端依赖已安装：

```bash
cd frontend
npm install
cd ..
```

- 数据库已有项目所需的资金精度 schema。`cmd/api` 启动时不会执行 `migrations/` 目录下的精度迁移脚本；它会对少量 outbox/恢复辅助表执行源码内的 GORM `AutoMigrate`，并只读检查资金表 schema。不要把这理解为脚本自动完成数据库版本迁移。

### 环境变量

认证配置缺失时 API 可以启动，但不能登录。建议在项目根目录创建本地 `.env.local`（该文件已被 `.gitignore` 忽略），或者通过 shell 导出：

```dotenv
DEMO_USER_ID=test_stress
DEMO_USER_PASSWORD=请在本机设置，不要提交
AUTH_TOKEN_SECRET=请在本机生成并保存，不要提交
AUTH_TOKEN_TTL=24h
```

`dev.sh` 也接受：

```bash
./dev.sh up --env-file /path/to/private/felix-demo.env
```

环境文件只会被 shell 读取，不会复制到仓库，脚本不会回显密码或 token secret。缺少 `DEMO_USER_PASSWORD` 或 `AUTH_TOKEN_SECRET` 时，脚本会明确警告，但不会猜测、生成或打印它们。

安全默认值：

- `BOT_AUTO_FUND=0`：Bot 启动不会自动通过账本补充演示资金。
- `ADMIN_USER_IDS` 未配置时，管理端 Bot 充值接口一律返回 403（功能关闭）。
- `ENABLE_TEST_BALANCE_API` 未设置时不启用测试充值/扣减路由。
- 如果你主动在私有环境中设置 `ENABLE_TEST_BALANCE_API=1`，脚本只会警告，仍不会调用充值接口。
- 脚本默认使用 Compose 中已有的本地连接配置：MySQL `127.0.0.1:13306`、Redis `127.0.0.1:16379`。需要不同配置时请用环境文件覆盖。

#### 管理端：Bot 演示资金充值（可选）

给 Bot 账户充值需要管理员身份，管理员身份**只能由服务端配置决定**，请求体/请求头里的任何 `user_id` 都不具备权限含义：

```dotenv
# 逗号分隔的服务端可信管理员 user_id 列表；不配置则管理接口关闭（403）
ADMIN_USER_IDS=test_stress
```

配置后重启 API（`./dev.sh restart`），再调用：

```bash
curl -X POST "http://localhost:8080/api/v1/admin/bots/maker/fund" \
  -H "Authorization: Bearer <管理员登录返回的令牌>" \
  -H "Content-Type: application/json" \
  -d '{"asset":"USDT","amount":"100000","request_id":"demo-maker-usdt-001","description":"Demo funding"}'
```

约束：

- `bot_id` 只接受 `maker` / `taker-a` / `taker-b`（也可直接用账户名 `bot_maker` / `bot_taker_a` / `bot_taker_b`）；目标账户固定为这三个，不接受任意 `user_id`。
- `amount` 必须是十进制字符串（BTC 最多 8 位小数，USDT 最多 10 位），大于 0，不接受 JSON Number。
- `request_id` 必填，是幂等键：同一个 Bot 账户用同一个 `request_id` 重复提交会返回 `409 duplicate`，不会重复入账。
- 入账走真实 Ledger `DEPOSIT`：余额与流水在同一事务内完成，流水 EventID 为 `deposit:botfund:<user_id>:<request_id>`，描述包含 `bot demo funding` 与管理员身份。

#### 备用运维工具：Demo Funding CLI（`cmd/demo-funding`）

当 API 未启动或不想走 HTTP 时，可用 CLI 直接为三个 Bot 账户充值。它与管理充值 API **共用同一资金入账逻辑**（`BalanceRepo.AddBalanceWithRequestIDAndDesc`），因此 EventID、事务边界与幂等性完全一致。

```bash
export MYSQL_DSN='root:root@tcp(127.0.0.1:13306)/cex?charset=utf8mb4&parseTime=True&loc=Local'
export DEMO_FUNDING_ALLOWED_DATABASES=cex   # 数据库名白名单，必须显式配置

go run ./cmd/demo-funding \
  --user_id bot_maker --asset BTC --amount 1 \
  --request_id cli-maker-btc-001 --desc "Demo funding"
```

约束与行为：

- `--user_id` 只接受 `bot_maker` / `bot_taker_a` / `bot_taker_b`；`--asset` 只接受 `BTC` / `USDT`。
- `--amount` 必须是十进制字符串（BTC ≤ 8 位小数、USDT ≤ 10 位小数），大于 0，不接受科学计数法。
- `--request_id` 必填，EventID 固定为 `deposit:botfund:<user_id>:<request_id>`：同一个 Bot 用同一个 ID 无论从 CLI 还是 HTTP 调用都只入账一次，重复执行会提示「重复请求」。
- 执行前会打印数据库名、账户、资产、金额、request_id、描述与 EventID，必须完整输入 `YES` 才会入账；其他输入一律取消。
- 不执行任何迁移/DDL/清理，不打印 DSN 或连接信息；`MYSQL_DSN` 或 `DEMO_FUNDING_ALLOWED_DATABASES` 缺失、或库名不在白名单时直接拒绝执行。
- 退出码：`0` 成功、`2` 参数错误、`3` 配置/白名单错误、`4` 连接失败、`5` 重复请求、`6` 资金事务失败、`7` 用户取消。
- 数据库集成测试需 `TEST_MYSQL_DSN` 指向**隔离测试库**（未设置时自动 SKIP，且显式拒绝 `cex`）。

## 3. 日常命令

```bash
./dev.sh up
./dev.sh status
./dev.sh login
./dev.sh logs
./dev.sh logs api
./dev.sh logs market -f
./dev.sh down
./dev.sh restart
./dev.sh help
```

- `login` 检查 API `/health` / `/ready`，并用配置的演示账号调用 `POST /api/v1/auth/login`。成功时只输出登录用户和令牌过期时间，**不输出、不保存 Token**；失败时给出明确错误（如“用户名或密码错误”）。这是 Shell 层的认证检查，与浏览器 localStorage 中的登录态是独立的——浏览器仍需在 `http://localhost:5173/` 登录页用同一演示账号登录一次，前端自己把令牌保存在浏览器中。

- `up` 启动默认服务。重复执行会识别本脚本记录的 PID 并跳过，不重复启动；如果端口被外部进程占用，只报告并跳过，不会杀掉或覆盖它。Go 服务在启动前会用 `go build` 编译到 `.local-run/bin/`（命中 Go 构建缓存后很快），不会在仓库根目录生成 `cex-api`、`market-data` 等编译产物。
- `status` 同时显示 Docker 容器状态、进程归属、PID 和健康检查。API 优先检查 `http://localhost:8080/ready`，行情检查 `http://localhost:8090/ready`，前端检查 `5173`，Gateway 检查 `8081/health`。
- `down` 只处理 `.local-run/state` 中身份匹配的本脚本 PID，以及 `.local-run/state/docker-started` 中由本次脚本启动的 cex MySQL/Redis/Kafka 容器。进程先 SIGTERM，等待 15 秒仍不退出才对同一 PID SIGKILL。
- `restart` 按上次启动参数执行 down/up。
- `logs` 读取 `.local-run/logs/`；不指定服务显示各服务最近日志，指定 `-f` 跟随单个日志。

浏览器地址：`http://localhost:5173/`。

### 启动前自动清理（`up` 的第一步）

每次 `./dev.sh up` 会在启动服务之前执行一次**只针对本地运行状态**的清理，输出在 `== 0. 启动前清理 ==` 段落里：

| 清理对象 | 判定方式 | 行为 |
|---|---|---|
| `.local-run/state/*.pid` | 进程不存在，或命令行里不含本脚本记录的二进制绝对路径 | 只删除状态文件，**不发送任何信号**，因此不会误杀别人的进程 |
| `.local-run/state/docker-started` | 记录的容器已不在运行 | 只删除失效记录，容器与 volume 不动 |
| `.local-run/logs/*.log` | 单个文件超过 1MB | 改名为 `xxx.log.<时间戳>` 归档，当前日志置空；每个服务最多保留最近 5 份归档。历史日志不会被直接删除 |
| `frontend/node_modules/.vite` | 目录存在且 `5173` 端口没有前端进程 | 删除这个可重建缓存；若已有 Vite 在跑则跳过并提示 |

**永远不会被自动清理**（脚本里没有任何对应命令）：

- MySQL 数据库、表、记录；任何 TRUNCATE / DROP / DELETE 业务数据
- Redis DB / key / Snapshot / WAL 记录，也没有 `FLUSHDB` / `FLUSHALL`
- Outbox PENDING / DEAD 事件
- 订单、成交、余额、Ledger、资金流水
- Docker volume、`docker compose down -v`、`docker volume prune`
- `./data/*`、数据库备份文件
- `.env.local` / `.env` 等用户配置
- `frontend/node_modules`、`package-lock.json`、`frontend/dist`

端口被外部进程占用时仍然只提示并跳过，不会清理或覆盖它。

### 隔离测试端口（可选）

如果默认端口已被其他会话占用，只想验证脚本本身，可临时覆盖端口：

```bash
FELIX_API_PORT=18080 FELIX_MARKET_PORT=18090 FELIX_FRONTEND_PORT=15173 FELIX_GATEWAY_PORT=18081 ./dev.sh up
```

注意 `frontend/vite.config.js` 的代理目标是硬编码的 `8080`/`8090`，覆盖端口时浏览器代理仍会指向默认端口，因此这只用于隔离验证，不是日常演示用法。脚本发现端口被覆盖时会打印这条提醒。

### 与 `start_local.sh` 的区别

仓库里另有旧的 `start_local.sh`，它在前台 `go run cmd/api`，会清理 `8080` 端口上的进程，并把 `ENABLE_TEST_BALANCE_API` 默认设为 `1`。`dev.sh` 刻意不这样做：

- 不按端口清理进程，只管理自己记录并校验身份的 PID；
- 默认不开启测试余额 API；
- 后台运行并统一记录日志到 `.local-run/logs`。

两者不要同时使用。

## 4. Kafka 异步链路（可选）

只启动 Kafka：

```bash
./dev.sh up --with-kafka
```

同时启动 Kafka、Outbox Publisher、Event Consumer：

```bash
./dev.sh up --with-async
```

`--with-async` 会先启动并等待 `cex-kafka` healthy，然后确认 `KAFKA_TOPIC`（默认 `cex.order.events`）存在；缺少时只创建该 topic，不删除或重置已有 topic。Publisher 和 Consumer 分别实际运行：

- `cmd/outbox-publisher`：从 MySQL outbox 读取事件并发布到 Kafka。
- `cmd/event-consumer`：消费 Kafka topic 并写入消费幂等记录/相关处理。

可覆盖 `KAFKA_BROKERS`、`KAFKA_TOPIC`、`KAFKA_GROUP_ID`，但必须与实际 broker 和 topic 一致。异步服务启动失败时查看 `./dev.sh logs outbox` 或 `./dev.sh logs consumer`。

停止可选链路仍使用：

```bash
./dev.sh down
```

脚本不会执行 `docker compose down -v`，因此不会删除 Kafka、MySQL 或 Redis volume。

## 5. 健康检查和启动失败排查

### API `/ready` 失败

先看：

```bash
./dev.sh logs api
curl -i http://localhost:8080/health
curl -i http://localhost:8080/ready
```

常见原因：

- MySQL/Redis 未 healthy。
- 资金精度 schema 未准备好。API 源码对它默认 fail closed，不应通过猜测放行。
- 历史订单簿快照/WAL 恢复失败，交易门控保持关闭。
- 未设置认证变量时，API 通常仍能启动，但登录会不可用；这不一定导致 `/ready` 失败。

### Market Data `/ready` 失败

`/health` 只代表进程活着，`/ready` 还要求已有可用行情。Binance 网络不可达、外部 WS/REST 连接失败时，页面行情会显示加载失败或断开。看：

```bash
./dev.sh logs market
curl -i http://localhost:8090/ready
```

### 端口被占用

```bash
./dev.sh status
lsof -nP -iTCP:8080,8090,5173,8081 -sTCP:LISTEN
```

脚本会区分“本脚本启动”和“外部进程”。它不会停止当前已经运行的 API、Market Data、Vite，也不会影响 staking 使用的 `8088`、`23306`、RabbitMQ `5672/15672` 等端口。请由占用者自行管理，或使用不同的配置/端口（当前源码的 Vite 是 strictPort，不能自动换端口）。

### Docker 容器已存在但不是本脚本启动

`status` 会显示容器运行中但归属为外部/既有。`up` 会复用 healthy 的 `cex-mysql`、`cex-redis`、`cex-kafka`，`down` 不会停止它们。这样可以避免误伤其他本地会话或项目。

## 6. 数据安全承诺

`dev.sh` 不包含以下操作：

- `docker compose down -v`、volume 删除、数据库目录删除。
- `TRUNCATE`、`DROP`、`rm -rf`。
- 测试清理脚本、自动数据库精度迁移。
- 账户充值/扣减 API 调用。
- 自动生成生产密钥或把密钥打印到终端。
- 宽泛的 `pkill go`、`killall` 或按端口杀死不属于本脚本的进程。

API 进程自身的既有启动代码会对辅助表执行 GORM `AutoMigrate`，这是 `cmd/api/main.go`/`persistence.InitDB` 的现有行为，不是 `dev.sh` 添加的操作；资金表精度迁移仍需按仓库既有迁移流程由操作者单独确认和执行。

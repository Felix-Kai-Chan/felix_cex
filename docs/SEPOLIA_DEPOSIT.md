# Sepolia 原生 ETH 充值 — 运行指南

> **本系统是 Sepolia 测试网演示，不是主网生产充值系统。**
> 请勿在主网使用，也不要放入任何真实资产的私钥。

本文件说明如何运行「用户注册 → 登录 → MetaMask 钱包绑定 → Sepolia 原生 ETH 充值 → 确认数检查 → CEX 余额入账 → 充值记录查询」的后端闭环。

---

## 1. 两个独立进程

充值系统由两个**互相独立**的进程组成，它们只共享同一个 MySQL 数据库，不共享内存：

| 进程 | 入口 | 职责 |
|---|---|---|
| API | `cmd/api` | 注册登录、钱包绑定、余额/Ledger、订单撮合、充值记录查询 |
| Indexer | `cmd/chain-indexer` | 扫描 Sepolia 原生 ETH 转账、确认数检查、触发入账 |

```bash
# 终端 1：API
go run ./cmd/api

# 终端 2：Indexer（独立进程，可单独重启）
go run ./cmd/chain-indexer
```

> Indexer **不会**被 API 自动拉起，也不应把扫描循环塞进 API 进程。
> 两个进程可以分别部署、分别重启；Indexer 重启不会重复入账。

---

## 2. 首次准备

### 2.1 数据库迁移（人工执行）

充值相关表由迁移脚本管理，**不会被 API 或 Indexer 自动执行**：

```bash
# 人工审核后在维护窗口执行，本仓库不会自动跑
mysql -u root -p cex < migrations/20260616_users_wallets_deposits.sql
```

迁移脚本只新增表，不修改 `balances` / `ledgers` / `orders` / `trades`。

### 2.2 环境变量

复制 `.env.example` 并按需填写。所有密钥一律通过环境变量注入，源码不含任何密钥。

---

## 3. Sepolia RPC 配置

| 变量 | 必填 | 说明 |
|---|---|---|
| `SEPOLIA_RPC_URL` | 是 | JSON-RPC 地址，如 `https://sepolia.infura.io/v3/<YOUR_API_KEY>` |
| `SEPOLIA_CHAIN_ID` | 是 | 必须为 `11155111`（与 API 公共配置接口共享） |
| `SEPOLIA_RPC_TIMEOUT` | 否 | 单次请求超时，默认 `15s` |

启动时 Indexer 会调用 `eth_chainId` 校验节点身份；返回的 chain id 与配置不一致时拒绝启动。
日志中的 RPC 地址会被脱敏为 `https://host/***`，不会输出 URL 中的 API Key。

---

## 4. 统一接收地址

| 变量 | 必填 | 说明 |
|---|---|---|
| `SEPOLIA_RECEIVE_ADDRESS` | 是 | CEX 统一收款地址（公开地址，API 与 chain-indexer 共享） |

- 必须是合法的 EVM 地址，启动时会做格式校验并规范化为 EIP-55 形式。
- 只需要**公开地址**，系统**不需要**接收钱包私钥，也不做自动归集或提现。
- 不要把任何私钥、助记词写进环境变量或配置文件。
- **API 与 chain-indexer 必须使用相同的收款地址、链 ID 与确认数**：前端转账目标来自 API 的公共配置接口，Indexer 只扫描自己读到的地址；两者不一致会导致「转账成功但永远不会被扫描到」。
- `.env.example` 中该变量保持为空。不要填入任何无人控制的占位地址（例如全 0 地址）。

### 公共链配置接口（无需登录）

API 进程提供 `GET /api/v1/public/chain-config`，供前端读取充值所需的公开字段：

```json
{
  "chain_id": 11155111,
  "network_name": "Sepolia Testnet",
  "receive_address": "0x...",
  "native_asset": "ETH",
  "confirmations": 12,
  "configured": true
}
```

- 未登录即可访问，响应只包含上述 6 个字段，不含 RPC URL、API Key、DSN、令牌密钥或任何其他内部配置。
- 收款地址为空、格式非法、链 ID 不支持（非 11155111）或确认数非法时：仍返回 HTTP 200，但 `configured=false`、`receive_address=""`。
- 前端在 `configured=false`（或配置接口请求失败）时禁用充值发送，并提示「充值功能暂不可用：后端尚未正确配置 Sepolia 收款地址。」
- 前端不再保留独立的收款地址配置（不使用 `VITE_SEPOLIA_RECEIVE_ADDRESS` 作为转账依据）。

---

## 5. 起始区块与确认数

| 变量 | 默认 | 说明 |
|---|---|---|
| `SEPOLIA_START_BLOCK` | `0` | `0`/留空表示首次启动从当前最新区块开始；为减少回溯可显式指定更早的区块 |
| `SEPOLIA_CONFIRMATIONS` | `12` | 达到该确认数才允许入账 |
| `SEPOLIA_POLL_INTERVAL` | `12s` | 轮询间隔，支持 `12s` 或纯秒数 `12` |
| `SEPOLIA_BATCH_SIZE` | `50` | 单轮最多扫描的区块数 |
| `SEPOLIA_REWIND_DEPTH` | `64` | 检测到 reorg 时向前回退重扫的最大深度 |
| `SEPOLIA_AUDIT_INTERVAL` | `5m` | 历史充值 canonicality 全量审查间隔 |
| `SEPOLIA_AUDIT_PAGE_SIZE` | `100` | 历史审查分页大小，最大 1000 |
| `CHAIN_INDEXER_LOCK_NAME` | `cex:chain-indexer:11155111` | MySQL advisory lock 名称 |
| `CHAIN_INDEXER_LOCK_TIMEOUT` | `0` | 获取锁等待秒数；0 表示已有 Indexer 时立即退出 |

确认数语义：`confirmations = 最新区块高度 - 充值区块高度 + 1`。

---

## 6. Checkpoint 与重启续扫

- 扫描进度保存在 `indexer_checkpoints` 表（主键 `chain_id + scanner`）。
- 每扫完一个区块就把 checkpoint 推进到 `block + 1` 并记录该区块 hash 作为锚点。
- Indexer 重启后从 checkpoint 记录的 `next_block` 继续，不会从头重扫，也不会漏扫。
- RPC 临时失败时 checkpoint **不推进**，下一轮从同一高度重试，绝不跳过区块。
- 同一笔交易重复扫描不会产生重复充值记录（幂等键 `chain_id + tx_hash`），也不会重复入账。
- 每隔 `SEPOLIA_AUDIT_INTERVAL` 对 `DETECTED` / `CONFIRMING` / `CREDITED` 历史记录分页审查其原区块 canonical hash；RPC 失败不会被当成 reorg。
- 已入账记录发现 reorg 时保留 `CREDITED`、余额和 Ledger，Indexer 报严重错误并停止当前 Tick，不继续给其他充值入账。
- **部署顺序**：`migrations/20261111_funds_units_v2.sql`（balance/ledger 金额列改为 BIGINT 定点单位）必须在**首次 ETH 充值入账之前**执行完毕。该迁移含断言 `balances` 只允许 `asset IN ('BTC','USDT')`；若迁移前已产生 ETH 余额行，迁移会拒绝执行。
- 每次连接使用专属 MySQL advisory lock 连接；同名锁已被持有时第二个 Indexer 立即退出（`CHAIN_INDEXER_LOCK_TIMEOUT=0`）。锁连接断开后 MySQL 自动释放。

### Reorg 处理

1. 启动/每轮会用 checkpoint 中记录的上一块 hash 与链上实际 hash 比对，不一致则回退重扫。
2. 未入账的充值（`UNMATCHED` / `DETECTED` / `CONFIRMING`）所在区块 hash 变化时转为 `REORGED`，不会入账。
3. 已入账（`CREDITED`）的充值**不会**被自动回滚：保留余额与 Ledger，只记录严重错误日志，等待人工补偿。

---

## 7. 用户如何绑定 MetaMask

1. 用户在 API 注册：`POST /api/v1/auth/register`，再登录 `POST /api/v1/auth/login` 获取 Bearer Token。
2. 前端把网络切换到 Sepolia（chain id `11155111`）。
3. 请求挑战：`POST /api/v1/me/wallet/challenge`（body：`address`、`chain_id`）。
4. 用户用 MetaMask 对返回的 `message` 执行 `personal_sign`。
5. 提交签名：`POST /api/v1/me/wallet/bind`（body：`challenge_id`、`address`、`signature`、`chain_id`）。

签名消息绑定：CEX 用户 ID、钱包地址、Sepolia chain id、服务端配置的 domain/origin、一次性 nonce、过期时间。
nonce 由服务端安全随机生成、5 分钟过期、只能消费一次；同一地址在同一链上只能绑定一个 CEX 用户。

---

## 8. 支持与不支持

**只支持**

- Sepolia 原生 ETH。
- 普通区块交易（EOA 直接转账）。
- `to` 等于 `SEPOLIA_RECEIVE_ADDRESS`。
- `from` 能匹配到已绑定的钱包。
- 达到 `SEPOLIA_CONFIRMATIONS` 后入账。
- 金额必须能精确表示为 1e8 内部精度（1 ETH = 100,000,000 units），否则记为 `PRECISION_UNSUPPORTED`。

**不支持**

- ERC20 代币充值。
- 主网。
- 合约内部 ETH 转账（只读普通交易的 `from`/`to`/`value`）。
- 自动归集、提现。

---

## 9. ETH 余额查询与资产边界

ETH 是链上充值记账资产，**不进入 BTC/USDT 撮合系统**，也不会出现在 `assetScales`（交易资产精度表）中。

已充值的 ETH 余额与流水通过认证接口查询，身份只来自登录令牌，不能通过传入 `user_id` 查询他人：

| 接口 | 说明 |
|---|---|
| `GET /api/v1/balance/:user_id/ETH` | ETH 可用/冻结/合计余额，按 1e8 内部精度格式化为十进制字符串 |
| `GET /api/v1/ledger/:user_id` | 包含 `DEPOSIT` 类型的 ETH 充值流水（同精度格式） |

- ETH 余额与流水沿用 BTC/USDT 相同的用户隔离规则（`user_id` 必须与令牌一致，否则 403）。
- ETH DEPOSIT 流水与 BTC/USDT 流水在同一 `ledgers` 表中返回，不会因为 ETH 未登记在交易资产精度表而导致接口报错。
- 严禁为了让 ETH 显示余额而把 ETH 加入 `assetScales`、`AssetScale`、`SymbolScales` 或任何下单资产白名单。
- 前端资产页展示 ETH 可用/冻结/合计余额；ETH 不得作为交易对或下单资产。

---

## 10. 充值记录查询

```http
GET /api/v1/me/deposits?page=1&limit=20
Authorization: Bearer <token>
```

- 身份只来自令牌，接口**不接受**任何 `user_id` 参数，无法查询他人记录。
- 默认每页 20 条，最大 100 条；按创建时间倒序。
- `page`/`limit` 非法时返回 400。

响应示例：

```json
{
  "items": [
    {
      "id": "dep_5f1c...",
      "tx_hash": "0xabc...",
      "asset": "ETH",
      "amount": "0.1",
      "status": "CREDITED",
      "confirmations": 12,
      "block_number": 5123456,
      "block_hash": "0xdef...",
      "from_address": "0x52908400098527886E0F7030069857D2E4169EE7",
      "to_address": "0x0000000000000000000000000000000000000000",
      "created_at": "2026-06-16T12:00:00Z",
      "updated_at": "2026-06-16T12:02:30Z",
      "raw_amount_wei": "100000000000000000"
    }
  ],
  "page": 1,
  "limit": 20,
  "total": 1
}
```

`amount` 是按 1e8 精度格式化的 ETH 十进制字符串，前端直接用 `amount`，不需要用 `raw_amount_wei` 自行换算。

---

## 11. 日志

Indexer 输出结构化 JSON 日志，包含：启动配置（RPC 已脱敏）、扫描进度（`scanned_blocks` / `next_block` / `latest_block`）、发现交易、确认进度、入账结果与错误。

```bash
LOG_LEVEL=DEBUG go run ./cmd/chain-indexer
```

---

## 12. 测试

```bash
# 纯单元测试（不连数据库、不连 RPC）
go test ./internal/chain/ ./internal/money/ ./internal/api/handler/

# 数据库集成测试：必须显式指向隔离测试库，未设置时自动跳过
TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3306)/cex_test?charset=utf8mb4&parseTime=True&loc=Local' \
  go test ./internal/persistence/
```

数据库测试会拒绝以 `cex` 演示库作为 `TEST_MYSQL_DSN`，绝不会误连开发/演示数据。

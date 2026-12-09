# FELIX CEX

[简体中文](README.md)

[![Click to watch the demo video](https://img.youtube.com/vi/NjU22IEWWLw/maxresdefault.jpg)](https://www.youtube.com/watch?v=NjU22IEWWLw)

> 💡 **Note**: If the cover image above is not clickable or the video fails to load due to network restrictions, please click **[here to watch the high-definition demo on YouTube](https://www.youtube.com/watch?v=NjU22IEWWLw)**.

FELIX CEX is a self-developed centralized exchange backend project, featuring core exchange functionalities including order matching, order lifecycle management, balance freezing, ledger-based accounting, and blockchain deposit and withdrawal flows.

The project is not yet ready for production deployment as a production-grade exchange. All features, architecture descriptions, and technical details are based on the current implementation. All screenshots are captured from the locally running application, with no fabricated trades, balances, or on-chain records.

---

## 1. Project Introduction

FELIX CEX is built around the model of "platform-custodied funds, customer-bound wallets, settlement after match":

- **Platform payout wallet**: a fixed Sepolia testnet wallet (Account 1). Withdrawals are signed by the platform private key and broadcast by the platform; Gas is paid by the platform.
- **Customer wallets**: users bind their own Sepolia address (e.g., Account 2) via MetaMask signature. Withdrawal destination must come from the currently logged-in user's bound wallet; the connected MetaMask address does not influence the withdrawal target.
- **Withdrawal confirmation**: after broadcast, 12 Sepolia confirmations are awaited before marking completed.
- **Fund accounting**: orders freeze balances, matches release them, and the Ledger records every fund movement. Idempotency and broadcast-unknown fail-closed handling are enforced.

---

## 2. Features

| Module | Description |
|--------|-------------|
| Matching engine | Limit order book (LIMIT/MARKET, TIF GTC/IOC/FOK), price-time priority, partial and full fills |
| Order management | Place, cancel, query orders; open orders / order history / trade history |
| Balance & Ledger | USDT/BTC/ETH balances (available / frozen / total), fund ledger entries |
| Authentication | Demo account login / database user registration, JWT-protected endpoints |
| MetaMask binding | EIP-191 signature challenge-response; bind a Sepolia address to the current account |
| Sepolia deposit | Indexer scans deposits to the unified receive address; credited after 12 confirmations |
| Sepolia withdrawal | Platform wallet signs and broadcasts; platform pays Gas; completed after 12 confirmations |
| Trading bots (auxiliary tools) | Provides multiple independent Bot accounts to simulate order interactions between different users. Uses Maker / Taker roles to help verify order matching, trade settlement, order state transitions, and account balance changes. Auxiliary tools for local development, demonstrations, and testing; not part of the exchange's core business services. |
| Health & readiness | `/health` liveness probe, `/ready` trading readiness probe |

---

## 3. Screenshots

All screenshots are taken from the real local frontend (Vite dev server on 5173, proxying API 8080), using a unified browser window size. Login uses a local preview account with a zero-balance initial state, so balance/order pages show their genuine empty state. Screenshots of real balances and on-chain records (e.g. `test_stress`) can be added manually later.

### System architecture

![System architecture](docs/assets/architecture.png)

### Page screenshots

| Page | Description |
|------|-------------|
| ![Trading terminal](docs/assets/trading-terminal.png) | **Trading terminal**: external reference price (Binance BTC/USDT), live order book, K-line chart, open orders, trade history |
| ![Order management](docs/assets/order-management.png) | **Order management**: open orders list (order ID, side, price, quantity, status, cancel action) |
| ![Trade history](docs/assets/trade-history.png) | **Trade history**: historical trade details (trade ID, order ID, side, price, quantity, time) |
| ![Assets & Ledger](docs/assets/asset-ledger.png) | **Assets & fund ledger**: balance cards (available / frozen / total), holdings table, ledger table |
| ![Wallet binding](docs/assets/wallet-binding.png) | **Wallet binding**: Deposit page MetaMask network & wallet block (Sepolia Testnet / Chain ID 11155111, disconnected state) |
| ![Deposit page](docs/assets/deposit-page.png) | **Deposit page**: unified Sepolia receive address, 12-confirmation note, deposit form and history |
| ![Withdrawal page](docs/assets/withdrawal-page.png) | **Withdrawal page**: platform sending wallet, withdrawal service status (enabled), destination from bound wallet, withdrawal history |

> Real deposit success, withdrawal success, and Etherscan transaction detail screenshots involve real transactions and signatures, so they are not fetched automatically here and are left for manual addition.

---

## 4. Tech Stack

- **Backend**: Go 1.25, Gin web framework, GORM + MySQL (felix_demo database), Redis (order book snapshots and WAL), go-redis, Prometheus client; `github.com/segmentio/kafka-go` is used only for the optional async event pipeline's Outbox → Publisher → Kafka delivery (the Consumer currently logs events only)
- **Frontend**: React + Vite, native fetch request layer, no state-management framework
- **Blockchain**: Sepolia testnet (Chain ID 11155111), EIP-191 MetaMask signature, Indexer scanning on-chain deposits
- **Infrastructure** (local development): Docker running MySQL (13306) and Redis (16379); Kafka (external listener 19092) and the API gateway (8081) are optional components, started only when the async event pipeline or gateway is needed

---

## 5. System Architecture

The system is divided into frontend, API access layer, core business, market data, on-chain components, and data persistence layers.

- **Core trading path (the actually running path)**: API → MySQL transaction (balance freeze, order, Ledger, Outbox) → in-memory matching → MySQL trade settlement → WebSocket
- **Optional asynchronous event pipeline (not on the core path)**: `Outbox (MySQL) → Standalone Publisher → Kafka → Standalone Consumer (idempotent deduplication; currently logs events only)`

Matching, settlement, and Ledger accounting all happen inside the API process through MySQL transactions and **do not depend on a message queue**; Kafka is not wired into the order-to-trade critical path (see 5.1).

![System architecture](docs/assets/architecture.png)

| Module | Purpose |
|--------|---------|
| Frontend | User interface; all API communication is JSON; protected endpoints carry JWT tokens |
| API access layer | Gin route distribution with separated public/protected routes; unregistered routes return JSON 404/405 so the frontend never mistakes a text 404 for JSON |
| Matching engine | In-memory limit order book executing price-time priority matching, producing trades and order changes |
| Order & fund service | Place/cancel orders, settlement, balance freeze/release, withdrawal signing and broadcast with confirmation polling |
| Market data | Binance REST/WebSocket market data for the frontend external reference price |
| On-chain components | Sepolia Indexer scans deposits; withdrawals are signed and broadcast by the platform wallet private key |
| Data persistence | MySQL stores orders, trades, balances, Ledger, wallet bindings, withdrawal records, and outbox events |
| Runtime state | Redis stores order book snapshots and WAL; snapshots + WAL + MySQL reconciliation rebuild the order book on restart |

### 5.1 Asynchronous Event Pipeline (optional, not on the critical trading path)

Full pipeline (unified wording used throughout the docs):

```
Outbox (MySQL) → Standalone Publisher → Kafka → Standalone Consumer (idempotent deduplication; currently logs events only)
```

This pipeline is genuinely implemented and covered by unit tests, but it is **not on the current critical trading path** and is not part of the API's default startup flow, so it should not be presented as a selling point. The facts are:

1. **Events are produced inside the transaction**: order creation, cancellation, and trade settlement write business events (`ORDER_CREATED` / `ORDER_CANCELLED` / `TRADE_FILLED`) into the `outbox` table with status `PENDING`.
2. **Committed in the same transaction as the business data**: the outbox row and the corresponding business data (balance freeze, order, trades, Ledger) are committed in the **same MySQL transaction**, keeping both atomic and consistent.
3. **Standalone Publisher process**: the separate `cmd/outbox-publisher` process polls `PENDING` rows and delivers them through `internal/mq.KafkaProducer.SendRaw` to `KAFKA_TOPIC` (default `cex.order.events`), marking rows `SENT` on success and `FAILED` on error.
4. **Standalone Consumer process**: the separate `cmd/event-consumer` process consumes Kafka messages as consumer group `cex-event-consumer` and deduplicates them through the `consumed_events` table.
5. **The Consumer only logs**: `handleEvent` currently emits structured logs only and does **not** implement trade notifications, risk control, account updates, or any other downstream business handling.
6. **Not in the default startup flow**: `./dev.sh up` does not start Kafka, `outbox-publisher`, or `event-consumer`; use `./dev.sh up --with-kafka` (Kafka only) or `./dev.sh up --with-async` (Kafka + Outbox Publisher + Event Consumer) when needed.
7. **Not on the core business path**: Kafka takes no part in the current order placement, in-memory matching, trade settlement, balance freezing, or Ledger accounting — all of these run inside the API process through MySQL transactions.
8. **Trading works without it**: even with Kafka, the Publisher, and the Consumer all stopped, the core trading business still works; outbox events may simply remain `PENDING`.

This implementation is **not** a Kafka-driven trading architecture, not a microservice architecture, and not a running asynchronous business system — it is only an optional event delivery channel outside the core path.

### Data flow (examples)

- **Place order**: frontend → API `/orders` → matching engine match → MySQL writes order and balance freeze → Ledger entry → WebSocket pushes trade.
- **Deposit**: user sends ETH to the receive address → Indexer scans and confirms (12 blocks) → MySQL credits balance + Ledger → frontend asset page refreshes.
- **Withdrawal**: frontend → `/me/withdrawals` → freeze funds → platform private key signs and broadcasts → 12-block confirmation → COMPLETED → Ledger debit + unfreeze.
- **Startup recovery**: MySQL order states + Redis WAL snapshots rebuild the order book → trading gate opens only after all recovery checks pass.
- **Optional async events (not on the core path)**: business events are written to Outbox in the same transaction → the standalone Publisher delivers them to Kafka → the standalone Consumer deduplicates with `consumed_events` (currently logs events only). Skipping this pipeline does not affect trading or fund crediting.

---

## 6. Matching Engine

The matching engine (`internal/engine`) maintains an in-memory limit order book per trading pair (bids sorted by price descending, asks ascending, time priority at the same price):

1. Client places a LIMIT or MARKET order; the API layer validates precision and balance before submitting to the engine.
2. The engine matches at price-time priority: a buy order at price ≥ best ask trades against the ask queue sorted by time.
3. Each trade produces a `Trade` record; both orders update status (NEW / PARTIALLY_FILLED / FILLED / CANCELED / EXPIRED); frozen amounts are released by the actually filled quantity.
4. MARKET orders trade against available counterparty depth as much as possible; remainders are handled per rules and are not left resting in the book.
5. IOC (immediate-or-cancel) and FOK (fill-or-kill) are supported.

---

## 7. Order Lifecycle

```
Place order → NEW (resting in book, funds frozen)
   ↓ partial fill
PARTIALLY_FILLED (filled portion released, remainder stays open)
   ↓ remaining fill / cancel
FILLED / CANCELED / EXPIRED (terminal states)
```

- Terminal orders no longer participate in matching; the Ledger records final fund changes.
- Users can cancel unfilled orders; cancellation releases all frozen funds.
- Order history and trade history are paginated via REST endpoints, filtered by the user ID inside the token; the frontend may not pass an arbitrary `user_id`.

---

## 8. Balance Management and Ledger

Balances use fixed-point integer storage (USDT up to 10 decimals, BTC/ETH up to 8 decimals); both frontend and backend handle amounts as strings to avoid floating-point issues:

- **Place order**: freeze the estimated maximum required funds (`available` decreases, `frozen` increases, `total` unchanged).
- **Fill**: release funds by the actually filled quantity and record the fund change for the taker side.
- **Ledger**: every fund movement (order freeze, match credit, withdrawal debit, deposit credit, etc.) is written to the ledger table with time, type, asset, amount changed, balance snapshot, and related document, for audit and reconciliation.
- Withdrawal requests freeze the amount first; on broadcast completion or confirmation, it is finalized or unfrozen on failure.

---

## 9. User Registration and Login

- **Demo account**: configured via `DEMO_USER_ID` / `DEMO_USER_PASSWORD` environment variables for local development login.
- **Regular users**: can register database users through the register endpoint; credentials managed by `UserService`.
- **Login**: valid credentials are issued a JWT (HMAC signed by `AUTH_TOKEN_SECRET`, with expiry); the frontend stores it in localStorage.
- Protected endpoints are validated by the authentication middleware; identity comes only from the token content; token expiry returns 401 and the frontend redirects to the login page.
- If `AUTH_TOKEN_SECRET` is not configured, login is unavailable and all protected endpoints return 401 (never silently open).

---

## 10. MetaMask Wallet Binding

Users connect MetaMask on the deposit/withdrawal page. Binding flow:

1. Frontend requests a signature challenge from the backend (`/me/wallet/challenge`).
2. MetaMask signs the challenge message (EIP-191 `personal_sign`).
3. Frontend submits the signature (`/me/wallet/bind`); the backend verifies the signature and address, binding the Sepolia address to the current logged-in account.
4. On success, that address becomes the account's ACTIVE Sepolia wallet and can serve as a withdrawal destination.

Security constraints:

- The platform wallet address (Account 1) cannot be bound to a regular user account, preventing self-transfer.
- The connected MetaMask address does **not** participate in withdrawal target selection; the withdrawal destination must come from the current logged-in account's bound Sepolia wallet, and the frontend may not pass a `to_address` to decide the target.
- Without a bound wallet, the withdrawal page prompts the user to complete signature binding on the deposit page first.

---

## 11. Sepolia ETH Deposit

1. The user sends native ETH to the unified receive address returned by the public config endpoint (Chain ID 11155111).
2. `chain-indexer` scans Sepolia blocks and identifies transfers to the receive address.
3. Deposit records are first marked pending confirmation, then credited after **12 block confirmations**.
4. After crediting, the user's ETH available balance increases and a Ledger entry is written.
5. The frontend deposit page shows the unified receive address, deposit history, and confirmation count; deposit status is determined by on-chain scan and backend crediting, not by the MetaMask transaction hash alone.

---

## 12. Sepolia ETH Withdrawal

Withdrawal is platform-custodied: the frontend does not decide the destination, and the platform wallet pays Gas.

1. The user enters an amount (up to 8 decimals, not exceeding available balance) on the withdrawal page and submits `/api/v1/me/withdrawals` (optional idempotency key).
2. Backend validates: account has a bound Sepolia wallet, sufficient balance, destination is not the platform wallet, and the withdrawal service is enabled.
3. The withdrawal service signs the transaction with the platform wallet (Account 1) private key; the destination comes from the current user's bound Sepolia wallet; Gas is paid by the platform.
4. Funds are frozen before broadcast; after broadcast the state goes `BROADCAST` → `CONFIRMING`, awaiting **12 block confirmations**.
5. Once confirmations are satisfied, the state becomes `COMPLETED`; the Ledger records the debit and funds are truly transferred out.
6. If the broadcast result is unknown (`BROADCAST_UNKNOWN`), fail-closed applies: no direct refund and no rebroadcast; existing safety logic handles it.

Withdrawal service enabled conditions: `SEPOLIA_PRIVATE_KEY` is parseable and its derived address matches `SEPOLIA_RECEIVE_ADDRESS` (i.e. platform wallet Account 1). If the private key is missing, unparseable, or mismatched, the withdrawal service stays disabled and the public config endpoint reports `withdrawal_enabled: false` with a safe reason (no private key exposed).

---

## 13. Data Persistence and Recovery

- **MySQL**: source of truth for orders, trades, balances, Ledger, wallet bindings, withdrawal records, deposit records.
- **Redis**: order book snapshots (Snapshotter) and write-ahead logs (WAL) for fast order book recovery on restart.
- **Startup recovery**: settlement recovery → GTD expiry handling → order book Load / WAL replay / MySQL reconciliation → all startup checks pass before AutoSave and background workers start; the trading gate opens last.
- The database is fixed to `felix_demo`; the historical `cex` database containing existing funds is **never** read or written by this process due to a missing `MYSQL_DSN`. Database migrations are managed by migration scripts; tests do not execute DDL.

---

## 14. Project Directory Structure

```
cex-backend/
├── cmd/                    # process entries: api / chain-indexer / market-data / gateway / outbox-publisher / event-consumer / reconcile / demo-funding
├── internal/
│   ├── api/                # Gin routes, handlers, middleware (auth), services (order/withdrawal/bot/fund/ledger)
│   ├── bot/                # three demo bots runtime
│   ├── chain/              # Sepolia config and Indexer scanning
│   ├── engine/             # matching engine (limit book, matching, snapshot/WAL/recovery)
│   ├── envload/            # .env.local loader (fills only unset keys, never overrides system environment)
│   ├── evmsign/            # EIP-191 signature verification and private key address derivation
│   ├── marketapi/ / marketdata/ / marketws/ / marketcache/  # market data service and cache
│   ├── money/              # fixed-point amount conversion
│   ├── persistence/        # GORM models and repositories (order/balance/ledger/withdrawal/wallet binding/deposit)
│   └── websocket/          # Hub and trading WebSocket
├── frontend/
│   ├── src/
│   │   ├── pages/          # Exchange / Assets / Deposit / Withdraw / Login / Register / BotCenter
│   │   ├── api/            # request layer (trade.js / deposit.js etc., safe JSON parsing)
│   │   ├── components/     # OrderBook / KLineChart / OrdersTabs / WalletConnect etc.
│   │   └── utils/          # amount formatting, Ethereum utilities, withdrawal gate checks
│   └── vite.config.js      # /api proxied to 8080, market data proxied to 8090
├── migrations/             # database migration scripts
├── test/                   # test entry and categories (run_all_tests.sh; default runs non-destructive tests only)
└── README.md / README_EN.md
```

---

## 15. Local Run

### Prerequisites

- Docker and Docker Compose for MySQL / Redis (Kafka is only needed for the optional async event pipeline).
- Go 1.25+ and Node.js (Vite).

### Start backend services

```bash
# 1. Start the local development environment (MySQL 13306 / Redis 16379 / API 8080 / Market Data 8090 / frontend 5173)
./dev.sh up            # or ./start_local.sh

# Optional: API gateway (:8081), Kafka, plus Outbox Publisher + Event Consumer (async event pipeline, not on the critical path)
./dev.sh up --with-gateway --with-async

# 2. Health check
curl http://localhost:8080/health   # {"status":"alive"}
curl http://localhost:8080/ready    # ready when trading is enabled
```

### Start frontend

`./dev.sh up` already starts the Vite frontend (5173). To start it separately:

```bash
cd frontend
npm install
npm run dev          # /api proxied to 8080, market data proxied to 8090
```

Open `http://localhost:5173` in the browser and log in with the configured demo account.

### Environment variables

The backend is configured via environment variables; sensitive values must not be written into code:

- `MYSQL_DSN` (default `felix_demo` database; never falls back to the historical `cex` database)
- `SEPOLIA_PRIVATE_KEY`, `SEPOLIA_RECEIVE_ADDRESS`, `SEPOLIA_RPC_URL` (withdrawal signing and receive address)
- `AUTH_TOKEN_SECRET`, `DEMO_USER_ID`, `DEMO_USER_PASSWORD`

Startup automatically loads `.env.local` from the project root, filling only unset keys; system environment variables take precedence and `.env.local` is never silently overridden. If the binary runs outside the project root, use `FELIX_ENV_FILE` to explicitly specify the config file path.

> `.env.local` is a local sensitive file, already in `.gitignore`; **do not commit it to Git**.

---

## 16. Testing

### Scope

- **Go unit tests**: 91 test files covering the matching engine, order status transitions, balance freeze/release, Ledger idempotency, wallet signature address verification, withdrawal destination selection (always the bound wallet, unaffected by the connected MetaMask address), public config field allowlist, `.env.local` loading, withdrawal service enabled/disabled reasons, etc.
- **Frontend unit tests**: 12 test files, 168 test cases all passing, covering amount formatting, withdrawal gating (address not configured vs withdrawal service disabled distinguished), request-layer non-JSON response handling (404 text/plain, HTML, empty body are not mistaken for normal JSON), 401/503 status code preservation, etc.

### How to run

```bash
# Backend all packages (DB integration tests auto-skip when TEST_MYSQL_DSN is unset; never connect to the old database)
go test ./... -count=1
go build ./...

# Frontend tests and build
cd frontend
npm test        # 168 pass, 0 fail
npm run build
```

The unified test entry `./test/run_all_tests.sh` runs only non-destructive unit tests and frontend builds by default. Database integration tests run only when `TEST_MYSQL_DSN` is explicitly set to an isolation database (name must pass validation, `cex` / `felix_demo` rejected), and never fall back to the `felix_demo` database. Historical dangerous scripts under `test/legacy/dangerous/` are not invoked by the default entry.

> A real Sepolia withdrawal was previously verified end-to-end on the `test_stress` account (platform wallet Account 1 paying, user wallet Account 2 receiving, completed after 12 confirmations). The README screenshots come from the local preview account's zero-balance initial pages; real balance and on-chain record screenshots may be added manually as needed, without sending further on-chain transactions.

# Sevkivo Project — Component Documentation

Bu dosya alt projelerin README.md dosyalarından otomatik üretilir.
Elle düzenlemeyin; güncellemek için `python3 scripts/sync-root-readme.py` çalıştırın.

Son senkronizasyonda 7 bileşen bulundu.

## Bileşenler

## delivery-plus-customer-app-dev

Kaynak: `delivery-plus-customer-app-dev/README.md`

<p align="center">
  <img src="./identity/app-icon.png" alt="Delivery Plus app icon" width="72">
  &nbsp;&nbsp;
  <img src="./identity/delivery-plus-logo.png" alt="Delivery Plus" width="300">
</p>

<h1 align="center">Delivery Plus Customer App</h1>

<p align="center">Browse restaurants, build a cart, check out and follow every order through delivery.</p>

<p align="center">
  <strong>DELIVERY PLUS</strong>
  &nbsp; × &nbsp;
  <a href="https://expo.dev"><img src="https://img.shields.io/badge/Expo-57-000020?logo=expo&logoColor=white" alt="Built with Expo 57"></a>
</p>

<p align="center">
  <a href="https://github.com/Delivery-Plus0/delivery-plus-customer-app"><img src="https://img.shields.io/badge/GitHub-Customer%20App-181717?logo=github&logoColor=white" alt="Customer app on GitHub"></a>
  <img src="https://img.shields.io/badge/React%20Native-0.86-20232A?logo=react&logoColor=61DAFB" alt="React Native 0.86">
  <img src="https://img.shields.io/badge/TypeScript-6-3178C6?logo=typescript&logoColor=white" alt="TypeScript">
  <img src="https://img.shields.io/badge/platforms-Android%20%7C%20iOS%20%7C%20Web-2E7D32" alt="Platforms: Android, iOS and web">
</p>

Built with **Expo 57 / React Native 0.86 / Expo Router / TypeScript**, and runs on Android, iOS and the web. The app talks only to the Delivery Plus API gateway. The backend (12 NestJS services, PostgreSQL, Redis, Kafka) lives in [Delivery-Plus0/delivery-plus](https://github.com/Delivery-Plus0/delivery-plus).

## Screens

<!-- Generated from the app's web build (screens in docs/screens); regenerate rather than edit by hand. -->
<table>
<tr>
<td align="center"><b>English</b></td>
<td align="center"><b>العربية</b></td>
</tr>
<tr>
<td align="center"><img src="docs/screens/tour-en.webp" width="260" alt="Every screen of the app in turn, in English"></td>
<td align="center"><img src="docs/screens/tour-ar.webp" width="260" alt="كل شاشات التطبيق بالترتيب، بالعربية"></td>
</tr>
<tr>
<td align="center"><a href="docs/screens/en/01-welcome.md">▶ Walk through, screen by screen</a></td>
<td align="center"><a href="docs/screens/ar/01-welcome.md">▶ جولة شاشة بشاشة</a></td>
</tr>
</table>

13 screens in a phone frame, in English and Arabic (right to left), from the web build with sample data. Each one has its own page with **Previous / Next**; all of them are in the [gallery](docs/screens/README.md). Photos: [Unsplash](https://unsplash.com/license).

## Features

| Area | What works |
| --- | --- |
| Account | Sign up, sign in (one request per submit, actionable errors), profile with avatar and delivery address |
| Browse | Restaurant list and search, restaurant page with menu |
| Cart and checkout | One-restaurant cart, quantity changes, checkout with order + payment (idempotency keys, so retries never double-charge) |
| Orders | Order history, and a **live order screen** led by the current phase: placed → preparing → **finding a driver** (with how long it has been searching) → driver assigned (driver card: first name, photo, vehicle, plate) → picked up → on the way → delivered. Cancel while allowed, with the rule shown |
| Driver on the map | While a delivery is in progress the order screen shows a street map with the driver's pin, labelled **Live** or **Last known location**, updated in real time with polling as fallback (see below) |
| Notifications | In-app notifications with an unread badge, one per order stage |

The drop-off address comes from the customer's profile at checkout (the backend copies it onto the order). Dispatch is automatic on the backend, so the delivery card goes from "Finding a driver" to "Driver assigned" by itself.

### Driver tracking on the order screen

The "Driver location" card follows the backend's tracking state (`GET /api/tracking/delivery/:id`, see the backend's `docs/services/tracking-service.md`). The state is the only input; the app never guesses it from a missing location:

| Backend `tracking` | The card shows |
| --- | --- |
| `NO_DRIVER` | "Finding a driver", no map |
| `AWAITING_LOCATION` | "Driver assigned · Waiting for location…", no map |
| `LIVE` | "Live · Updated 8 s ago", map with a red **Driver** pin at the reported position |
| `STALE` (no report for over 60 s) | "Last known location · Updated 4 min ago", dimmed map with a grey pin |
| `ENDED` (delivered or cancelled) | nothing: the card and the driver's position are gone |

- **Bad data:** invalid or missing coordinates show "location unavailable" and no pin.
- **Disconnected:** the last position stays on screen as **Last known location · reconnecting…**, never as "Live". This covers a failed refresh (offline, timeout, server error) and a dropped realtime stream with no successful refresh since.
- **The map:** OpenStreetMap raster tiles drawn with `expo-image`, centred on the driver, so there is no native map SDK, no API key and the same behaviour on every platform.
  - If tiles fail to load, the pin and the status still show.
  - Set `EXPO_PUBLIC_MAP_TILE_URL` to a proper tile provider in production.
  - There is no route, ETA or animated movement: the pin is exactly where the driver last reported.
- **Realtime, with polling as fallback (Phase 7 Step 3, #136):**
  - **The stream:** while the order screen is focused, `useDeliveryTracking` subscribes to `GET /api/tracking/delivery/:id/stream` (Server-Sent Events, read with `expo/fetch` streaming on native and web, authenticated with the session token). Each pushed snapshot is merged into the same cache entry the card reads, so the map moves as soon as the driver reports.
  - **Captions:** under the status:
    - **Live updates**: the stream is open.
    - **Reconnecting…**: it dropped and nothing fresh has arrived since.
    - **Updating every 10 s**: fallback polling is keeping the data fresh.
  - **Fallback:** the existing 10 s polling runs **only while the stream isn't open**, and stops again as soon as it reconnects.
  - **Reconnect:** a network error, a server close, an `error` event or 40 s without any byte (the server pings every 15 s) means the stream is gone. Retries wait 1, 2, 5, 10, 20, then 30 s (capped), one connection at a time, until the screen is left.
  - **When it stops:** on `ENDED`, on 401/403/404 (polling continues), on blur or unmount.
  - **Ordering:** pushed and polled snapshots both go through `mergeTracking`. For the same driver, an older position never replaces a newer one, and `ENDED` is final. The "Updated … ago" age keeps counting locally between pushes.
  - **Layers:** `services/tracking-stream.ts` (transport) → `state/tracking-realtime.ts` (connection state machine) → `state/tracking.ts` (data source) → `utils/tracking.ts` (`describeTracking`, the single state → UI mapping) → `components/driver-location-card.tsx` / `tracking-map.tsx`.
  - **Scope:** only this tracking card is realtime; the rest of the app still polls.

## Getting started

Requirements: Node.js 22, and the backend dev stack running locally (see the backend README; the gateway listens on `http://localhost:3000`).

```bash
cp .env.example .env.local     # EXPO_PUBLIC_API_BASE_URL=http://localhost:3000
npm ci
npm run web                    # or: npm start  (Expo Go / emulator)
```

On an Android emulator use `http://10.0.2.2:3000`; on a physical device use your machine's LAN IP. Development builds show the API URL on the sign-in screen.

Demo account (after `npm run seed:demo` in the backend): `demo.customer@example.com` / `password123`.

## Project structure

```text
src/
├── app/            Expo Router screens: (auth) welcome·sign-in·sign-up, (app)/(tabs) home·orders·notifications·profile, checkout, order/[id], restaurant/[id]
├── components/     UI building blocks (cards, delivery card, form inputs, alerts)
├── services/       API client (api.ts: timeouts, auth header, error mapping) and one module per backend resource
├── state/          Data hooks on top of useResource (cart, orders, deliveries, notifications, catalog, profile)
├── hooks/          useResource (cache, polling, in-flight dedupe), theme and debounce hooks
├── config/         API base URL
├── utils/          Formatting and small pure helpers (unit-tested)
└── test/           Test setup
e2e/                Maestro flows (smoke, regression, business) and the runner
.project-context/   Architecture and contract notes for contributors and AI agents
planning.md         Status, current sprint and roadmap for the app and the backend it depends on
```

## Testing

| Level | Command |
| --- | --- |
| Typecheck | `npm run typecheck` |
| Lint (zero warnings) | `npm run lint` |
| Unit tests (vitest) | `npm test` |
| UI / E2E (Maestro, web) | `node e2e/scripts/run.mjs --suite smoke --build --headless` against the backend's isolated E2E stack (`npm run e2e:env:reset` in the backend repo) |

The E2E suites cover the customer journey (smoke), failure paths, authorization and offline recovery (regression), and the full order → delivery cycle (business). See [e2e/README.md](e2e/README.md).

## CI

| Workflow | What it proves |
| --- | --- |
| CI | `npm ci`, typecheck, lint, unit tests, web export (catches broken imports and render-time errors) |
| E2E (Maestro) | Pull requests: smoke suite against the backend E2E stack. Nightly and manual: every suite |
| Security | CodeQL, `npm audit` (blocks on critical) and a Trivy filesystem/secret scan |

## Branches and contributing

`dev` is the default branch; `testing` is protected; `main` holds releases. See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## License

See [LICENSE](LICENSE).

---

## delivery-plus-dev

Kaynak: `delivery-plus-dev/README.md`

<p align="center">
  <img src="./assets/logo_nest.png" alt="Delivery Plus" width="420">
</p>

<h3 align="center">A cloud-native, event-driven microservices platform for on-demand delivery</h3>

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/badge/license-MIT-red.svg" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/node-22-red.svg" alt="Node 22">
  <img src="https://img.shields.io/badge/NestJS-10-red.svg?logo=nestjs&logoColor=white" alt="NestJS 10">
  <img src="https://img.shields.io/badge/TypeScript-5-red.svg?logo=typescript&logoColor=white" alt="TypeScript">
  <img src="https://img.shields.io/badge/Docker-ready-red.svg?logo=docker&logoColor=white" alt="Docker Ready">
  <img src="https://img.shields.io/badge/PostgreSQL-16-red.svg?logo=postgresql&logoColor=white" alt="PostgreSQL 16">
  <img src="https://img.shields.io/badge/Redis-cache-red.svg?logo=redis&logoColor=white" alt="Redis">
  <img src="https://img.shields.io/badge/Kafka-events-red.svg?logo=apachekafka&logoColor=white" alt="Kafka">
</p>

<p align="center">
  <img src="https://img.shields.io/badge/PRs-welcome-red.svg" alt="PRs Welcome">
  <img src="https://img.shields.io/badge/open%20source-yes-red.svg" alt="Open Source">
  <a href="https://github.com/Delivery-Plus0/delivery-plus/actions/workflows/ci.yml"><img src="https://github.com/Delivery-Plus0/delivery-plus/actions/workflows/ci.yml/badge.svg?branch=dev" alt="CI"></a>
  <img src="https://img.shields.io/badge/code%20style-eslint-red.svg" alt="Code Style: ESLint">
  <img src="https://img.shields.io/badge/tests-jest-red.svg?logo=jest&logoColor=white" alt="Tests: Jest (workspace tests)">
</p>

<p align="center">
  <a href="#-the-delivery-plus-platform">Platform</a> ·
  <a href="#-project-status">Status</a> ·
  <a href="#-architecture">Architecture</a> ·
  <a href="#-tech-stack">Tech Stack</a> ·
  <a href="#-services">Services</a> ·
  <a href="#-getting-started">Getting Started</a> ·
  <a href="#-testing">Testing</a> ·
  <a href="#-contributing">Contributing</a> ·
  <a href="#contributors">Contributors</a> ·
  <a href="#-license">License</a>
</p>

---

## <img src="./assets/icons/overview.png" width="26" valign="middle"> Overview

**Delivery Plus** is a backend food-delivery platform built as independently deployable **microservices** that communicate over REST and **Kafka** events. Domain responsibilities are separated across auth, users, restaurants, menus, carts, orders, payments, drivers, deliveries, tracking, and notifications. PostgreSQL-backed services own relational data; cart and tracking use Redis; images live in S3-compatible object storage, uploaded directly by clients through presigned POST policies; the gateway owns no domain data.

For a one-page status of what is implemented, partial, or missing today, see [`.project-context/16-current-state.md`](./.project-context/16-current-state.md).

This is the **backend** of the Delivery Plus platform — no frontend/UI is included here by design. The customer, driver and restaurant apps live in companion repositories (below) and, like any third-party client, talk to the platform only through the **API Gateway**.

## <img src="./assets/icons/overview.png" width="26" valign="middle"> The Delivery Plus platform

Delivery Plus connects three roles around one order: a **customer** orders from a **restaurant**, the restaurant prepares it, the platform dispatches a **driver**, and everyone follows the same order and delivery state in real time.

```text
Delivery Plus  (github.com/Delivery-Plus0)
│
├── delivery-plus                  Backend platform (this repository)
│   └── 12 NestJS services behind one API Gateway · Kafka events · PostgreSQL · Redis · S3
│
├── delivery-plus-customer-app     Customer app (Expo / React Native: Android, iOS, web)
│   └── browse · cart · checkout · order status · live driver tracking · alerts
│
├── delivery-plus-driver-app       Driver app (Expo / React Native)
│   └── online/offline · automatic job assignment · pickup → delivered · location sharing
│
└── delivery-plus-restaurant-app   Restaurant app (Expo / React Native, web-first)
    └── incoming orders · kitchen workflow (preparing → ready for pickup) · availability
```

| Repository | Responsibility | Visibility |
|---|---|---|
| [`delivery-plus`](https://github.com/Delivery-Plus0/delivery-plus) | Business rules, data, events, auth and the public API. The single source of truth for order, payment, delivery and tracking state; also hosts the project-wide issue tracker and roadmap milestones. | Public |
| [`delivery-plus-customer-app`](https://github.com/Delivery-Plus0/delivery-plus-customer-app) | The customer experience. | Public |
| [`delivery-plus-driver-app`](https://github.com/Delivery-Plus0/delivery-plus-driver-app) | The driver experience. | Public |
| [`delivery-plus-restaurant-app`](https://github.com/Delivery-Plus0/delivery-plus-restaurant-app) | The restaurant experience. | Public |
| `delivery-plus-admin-app` | The staff console (operations, support, onboarding, finance). Built from Production 3 on. | Private |

The customer, driver and restaurant apps share one UI kit, kept byte-identical against [`clients/kit-manifest.json`](./clients/kit-manifest.json) in this repository. It covers dialogs, sheets, toasts, sessions, the email-code screen, and Arabic/English with RTL. The admin app joins it in Production 3.

How they interact: every app calls the API Gateway over HTTPS with a JWT whose role (`CUSTOMER`, `DRIVER`, `RESTAURANT_OWNER`) decides what it may do; the apps never talk to each other or to individual services. State changes flow through the backend (for example: restaurant marks an order ready → `order.ready_for_pickup` → automatic dispatch assigns an online driver → the driver app sees the job → the customer app shows the driver and the live map). Each app's E2E suite runs against this repository's isolated E2E stack, and the customer app's business flow drives all three apps in one browser.

## <img src="./assets/icons/overview.png" width="26" valign="middle"> Project status

Honest status, tracked in this repository's [milestones](https://github.com/Delivery-Plus0/delivery-plus/milestones) and the [production roadmap](./docs/roadmap/production.md). Details per area: [`.project-context/16-current-state.md`](./.project-context/16-current-state.md).

**Implemented**
- **Accounts:**
  - customer, driver, restaurant owner and staff (admin) roles;
  - 15-minute access tokens with rotating refresh tokens, where reusing an old refresh token ends the session;
  - sign-out everywhere, account suspension and staff permissions;
  - services call each other as a separate `SYSTEM` identity;
  - email verification by a 6-digit code (Amazon SES);
  - phone verification by SMS code, and password change and reset by SMS code;
  - per-client rate limits behind proxies (`TRUSTED_PROXY_HOPS`).
- **Catalogue and ordering:**
  - restaurants, menus with categories, images, availability and archiving;
  - an atomic Redis cart;
  - checkout with a server-side delivery fee (EGP);
  - idempotent order creation, cancellation and refund rules, reject-with-reason for restaurants.
- **Events:** order and delivery events go through a transactional outbox; Kafka consumers deduplicate, retry, and park failures in dead-letter topics.
- **Payments:** **simulated** only, with no real card provider yet. The simulator refuses to run in production.
- **Delivery:**
  - automatic dispatch to verified drivers only;
  - the delivery lifecycle (assigned → picked up → in transit → delivered);
  - a driver earnings ledger and wallet;
  - customers rate drivers.
- **Live tracking:** the driver's location is bound to the active delivery, with server-sent events and a polling fallback, and a customer-safe driver card.
- **Notifications:** in-app, localized by message key (Arabic and English). No push notifications yet.
- **Media:** S3-compatible uploads through presigned POST.

**In progress:** the [production roadmap](./docs/roadmap/production.md), 10 milestones from a hotfix to a paid pilot.
- **Production 0** (hotfix) is done.
- **Production 1** (accounts and sessions) is done in this repository. The apps' password change and reset screens are the last open part.
- **Production 2** (onboarding and service area) has started with fair, longest-idle dispatch (#210).

**Planned / not built yet** (see the roadmap):
- Driver and restaurant onboarding, delivery areas (M2).
- The admin console (M3–M4).
- Staging, hardening and the NestJS upgrade (M5).
- Real payments, settlements and payouts (M6).
- Real SMS, push notifications, background location (M7).
- ETA estimation (the contract exists, no estimator).

## <img src="./assets/icons/architecture.png" width="26" valign="middle"> Architecture

```mermaid
flowchart LR
    Client[Client Apps] --> GW[API Gateway]

    GW --> AUTH[Auth Service]
    GW --> USER[User Service]
    GW --> REST[Restaurant Service]
    GW --> MENU[Menu Service]
    GW --> CART[Cart Service]
    GW --> ORD[Order Service]
    GW --> PAY[Payment Service]
    GW --> DEL[Delivery Service]
    GW --> DRV[Driver Service]
    GW --> TRK[Tracking Service]
    GW --> NOTIF[Notification Service]

    AUTH --> USER
    USER --> ORD
    MENU --> REST
    CART --> MENU
    ORD --> CART
    ORD --> REST
    PAY --> ORD
    DEL --> ORD
    DEL --> DRV
    TRK --> DEL
    TRK --> DRV

    ORD -.->|order.events| KAFKA[(Kafka)]
    PAY -.->|payment.events| KAFKA
    DEL -.->|delivery.events| KAFKA

    KAFKA -.->|payment + delivery events| ORD
    KAFKA -.->|order, payment, delivery events| NOTIF

    CART -.->|carts| REDIS[(Redis)]
    TRK -.->|live location| REDIS

    USER -.->|avatars| S3[(S3-compatible storage)]
    REST -.->|images| S3
    MENU -.->|images| S3

    AUTH --> PG[(PostgreSQL)]
    USER --> PG
    REST --> PG
    MENU --> PG
    ORD --> PG
    PAY --> PG
    DRV --> PG
    DEL --> PG
    NOTIF --> PG
```

Every service is self-contained and shares a common foundation through the internal `shared` library. The shared package provides enums, transition helpers, Kafka/Redis helpers, S3 media storage, internal service authentication, JWT and role guards, logging, and common NestJS utilities. Redis is also used for caching, rate limits, and internal-auth nonces, which the diagram omits for readability. Kafka consumers deduplicate events per consumer group in Redis, retry a failing handler three times, then park the message in a `<topic>.dlq` dead-letter topic that `npm run kafka:dlq` can list and replay; events are keyed by `orderId`. Order and delivery events go through a transactional outbox (written in the same database transaction as the state change, then relayed to Kafka); payment-service still publishes directly, at most once per payment status.

## <img src="./assets/icons/tech_stack.png" width="26" valign="middle"> Tech Stack

| Layer | Technology |
|---|---|
| Runtime | Node.js 22 LTS |
| Language | TypeScript 5 |
| Framework | NestJS 10 |
| Database | PostgreSQL 16 |
| Cache / Real-time state | Redis 7 |
| Messaging / Events | Apache Kafka |
| Media storage | S3-compatible object storage (SeaweedFS in local dev/test) |
| Containerization | Docker & Docker Compose |
| Testing | Jest (unit + e2e) |
| Shared internals | Custom `shared` package (events, guards, filters, utils) |

## <img src="./assets/icons/services.png" width="26" valign="middle"> Services

| Service | Responsibility |
|---|---|
| `api-gateway` | Single entry point and routing; blocks internal routes and refuses service tokens from outside; forwards the client IP for rate limits |
| `auth-service` | Credentials, access and refresh tokens, sessions, account status, staff permissions, email verification, password change and reset |
| `user-service` | User profiles, avatars, Egyptian phone numbers and SMS codes |
| `restaurant-service` | Restaurant records, status and images |
| `menu-service` | Menu categories and items, availability, images, archiving |
| `cart-service` | Shopping cart (Redis-backed, compare-and-set writes) |
| `order-service` | Order lifecycle, delivery fee, cancellation rules, outbox events |
| `payment-service` | Payments and refunds (simulated provider) |
| `driver-service` | Driver profiles, verification gate, availability and the dispatch queue |
| `delivery-service` | Automatic dispatch, delivery lifecycle, driver earnings ledger, ratings |
| `tracking-service` | Live location tracking (Redis-backed, server-sent events) |
| `notification-service` | In-app notifications for every order stage |
| `audit-service` | Append-only log of every staff action (staff routes only) |

Every service, including the API Gateway, exposes a `/health` route used by Compose healthchecks. These are liveness checks; they do not prove that Kafka, Redis, or downstream services are reachable. Services generally follow `controllers → services → repositories/entities`, with variations by service.

## <img src="./assets/icons/getting_started.png" width="26" valign="middle"> Getting Started

### Prerequisites

- **Node.js 22** (22.15 or newer). CI and the Docker images use Node 22.
- **Docker** with Compose v2 (Docker Desktop on Windows/macOS). Give Docker at least **8 GB of memory**: the stack runs 12 services plus PostgreSQL, Redis, Kafka and object storage.
- **Git.** On Windows, keep line endings as committed (`git config core.autocrlf input` or `false`): workflow files must stay LF.

### Run the backend locally

```bash
# 1. Clone and install
git clone https://github.com/Delivery-Plus0/delivery-plus.git
cd delivery-plus
npm ci

# 2. Start the development stack: infrastructure + all services. --wait returns once every
#    healthcheck passes; the first build takes several minutes.
docker compose -f docker-compose.base.yml -f docker-compose.dev.yml up -d --build --wait --wait-timeout 300

# 3. Check it is up
curl http://localhost:3000/health

# 4. Create sample data through the API Gateway, then run the critical-path check
npm run seed
npm run e2e
```

No `.env` file is needed for the development stack: `docker-compose.dev.yml` has safe local defaults. Copy [`.env.example`](./.env.example) to `.env` only to override them. Never commit `.env`.

**What runs where (development stack)**

| What | Address |
| --- | --- |
| API Gateway (the only entry point for clients) | `http://localhost:3000` |
| Aggregated API docs (Swagger UI) | `http://localhost:3000/docs` |
| Public OpenAPI contract (for Apidog/Postman) | [`docs/openapi/delivery-plus-public.json`](./docs/openapi/delivery-plus-public.json) |
| Object storage (S3 API, SeaweedFS) | `http://localhost:9000` |
| Kafka (for host tools) / Kafka UI | `localhost:9092` / `http://localhost:8085` |

The services, PostgreSQL and Redis aren't published to the host; everything goes through the gateway, as for real clients.

**Accounts you can sign in with**

| Account | Created by | Email / password |
| --- | --- | --- |
| Customer, restaurant owner, driver | `npm run seed` | `customer@example.com`, `owner@example.com`, `driver@example.com` / `password123` |
| Demo customer with orders in every state | `npm run seed:demo` | `demo.customer@example.com` / `password123`; each demo restaurant other than Burger Palace has its own owner, `<name>.owner@example.com` (one restaurant per owner, #208) |
| Staff admin (all permissions) | the stack itself, at startup | `qa.admin@delivery-plus.test` / `Qa-Only-Admin-Passw0rd!` |

These are local test accounts only. On the development stack, new drivers are verified automatically (`DRIVER_AUTO_VERIFY`) and verification emails are kept in Redis instead of being sent (`EMAIL_PROVIDER=test`). SMS is disabled, so phone codes and password reset answer `503` here; use the E2E stack below to try them.

**Stop or reset**

```bash
docker compose -f docker-compose.base.yml -f docker-compose.dev.yml down       # stop, keep the data
docker compose -f docker-compose.base.yml -f docker-compose.dev.yml down -v    # stop and delete the data
```

### The E2E stack (what the apps' UI tests use)

An isolated copy with deterministic data, on different ports (gateway `:3100`, storage `:9100`), so it can run next to the development stack. It enables the test SMS and email senders, so every flow can be exercised.

```bash
npm run e2e:start       # build, start and seed (writes e2e-seed-manifest.json)
npm run e2e:env:reset   # wipe and start again
npm run e2e:env:down    # stop and delete its volumes
```

Details, test accounts and switches such as `JWT_EXPIRES_IN=60s` and `EMAIL_VERIFICATION_REQUIRED=true`: [`docs/e2e.md`](./docs/e2e.md).

### Run an app against your backend

Clone [`delivery-plus-customer-app`](https://github.com/Delivery-Plus0/delivery-plus-customer-app), [`delivery-plus-driver-app`](https://github.com/Delivery-Plus0/delivery-plus-driver-app) or [`delivery-plus-restaurant-app`](https://github.com/Delivery-Plus0/delivery-plus-restaurant-app). Each has a `.env.example` with `EXPO_PUBLIC_API_BASE_URL=http://localhost:3000`. Use `http://10.0.2.2:3000` from an Android emulator. Then `npm ci` and `npx expo start`, and sign in with a seeded account. See each app's README.

### Troubleshooting

- **A service stays unhealthy:** run `docker compose -f docker-compose.base.yml -f docker-compose.dev.yml logs <service>`. The usual causes are too little Docker memory, or a port already in use (3000, 9000, 9092, 8085).
- **Out of memory or `npm ci` crashing during the first build:** build the images one at a time (`docker compose -f docker-compose.base.yml -f docker-compose.dev.yml build <service>` for each), then run step 2 again.
- **`npm run seed` fails with ECONNREFUSED:** the stack isn't healthy yet; wait for step 2's `--wait` to finish.
- **The production-like root `docker-compose.yml`** needs real secrets (`JWT_SECRET`, `SYSTEM_JWT_SECRET`, …) and refuses to start without them. For development, use the base + dev overlays above.

### Validate the other Compose layouts

```bash
# deterministic test layout
docker compose -f docker-compose.base.yml -f docker-compose.test.yml config --quiet

# production-like validation (requires secrets explicitly)
# These values are for Compose configuration validation only and must never be used for deployment.
export POSTGRES_USER="compose_validation_user"
export POSTGRES_PASSWORD="compose_validation_only_7f3c2b"
export POSTGRES_USER_URLENCODED="compose_validation_user"
export POSTGRES_PASSWORD_URLENCODED="compose_validation_only_7f3c2b"
export JWT_SECRET="compose_validation_only_jwt_9a41d8"
docker compose -f docker-compose.base.yml -f docker-compose.prod.yml config --quiet
```

```powershell
# PowerShell equivalent
$env:POSTGRES_USER="compose_validation_user"
$env:POSTGRES_PASSWORD="compose_validation_only_7f3c2b"
$env:POSTGRES_USER_URLENCODED="compose_validation_user"
$env:POSTGRES_PASSWORD_URLENCODED="compose_validation_only_7f3c2b"
$env:JWT_SECRET="compose_validation_only_jwt_9a41d8"
docker compose -f docker-compose.base.yml -f docker-compose.prod.yml config --quiet
```

### API documentation

The API Gateway aggregates every service's Swagger docs at `http://localhost:3000/docs`. Each service also serves its own at `/docs` on its port when you run it outside Compose. The public contract the apps use is generated into [`docs/openapi/delivery-plus-public.json`](./docs/openapi/delivery-plus-public.json) (`npm run openapi:generate`, checked by `npm run openapi:validate`).

See [`docs/deployment.md`](./docs/deployment.md) for the Compose variants, ports, and environment configuration. `npm run seed` bootstraps the sample environment through the API Gateway only. It is safe to rerun: existing accounts and catalog records are reused, while each run creates a new order/payment/delivery scenario. `npm run e2e` assumes the seed has completed successfully. For manual testing of the customer app, `npm run seed:demo` adds a richer catalog (6 restaurants across OPEN/BUSY/CLOSED, categorized menus with sold-out items, cover and avatar images) and a demo customer (`demo.customer@example.com` / `password123`) with a profile, a filled cart, notifications, and orders in delivered, cancelled, failed-payment, preparing, and on-the-way states. It is also rerunnable and does not interfere with `npm run seed` / `npm run e2e`.

## <img src="./assets/icons/testing.png" width="26" valign="middle"> Testing

```bash
# unit tests for a given service
npm run test --workspace=services/order-service

# complete repository validation used by CI
npm run verify

# API-level local bootstrap and critical-path validation
npm run seed
npm run e2e
```

`npm run verify` runs every workspace's lint, unit tests and build. Run it before every pull request.

**CI on every pull request:**

| Workflow | What it checks |
| --- | --- |
| **CI** / **PR Quality Gate** | Lint, build and unit tests of every workspace; Compose validation |
| **Integration** | Starts the full stack, seeds it, and runs the critical-path workflow (`npm run e2e`) |
| **Migration Verification** | Runs every service's migrations against PostgreSQL, plus the database integration tests |
| **Docker Build** | Builds every service image and scans it with Trivy |
| **Security** | CodeQL, `npm audit` (blocking on critical), Trivy filesystem and secret scan |

The customer, driver and restaurant repositories run their own Maestro UI suites against this repository's E2E stack, on every pull request and nightly.

## <img src="./assets/icons/docs.png" width="26" valign="middle"> Documentation

- [`docs/roadmap/production.md`](./docs/roadmap/production.md): the production roadmap, rules for every issue, and owner decisions
- [`.project-context/`](./.project-context/00-INDEX.md): the project's knowledge base. Start with `00-INDEX.md`, then `16-current-state.md`.
- [`docs/architecture.md`](./docs/architecture.md): a deep dive into service boundaries and event flows
- [`docs/deployment.md`](./docs/deployment.md): environment variables, ports, deployment guide
- [`docs/services.md`](./docs/services.md): the per-service API reference
- [`docs/e2e.md`](./docs/e2e.md): the isolated E2E stack and its test data
- [`docs/runbooks/`](./docs/runbooks/README.md): operational guides, such as the first admin and Amazon SES email
- [`docs/books/`](./docs/books/README.md): an engineering library built on this codebase

### Related repositories

- [Delivery Plus Customer App](https://github.com/Delivery-Plus0/delivery-plus-customer-app) · [Driver App](https://github.com/Delivery-Plus0/delivery-plus-driver-app) · [Restaurant App](https://github.com/Delivery-Plus0/delivery-plus-restaurant-app)

## <img src="./assets/icons/contributing.png" width="26" valign="middle"> Contributing

Contributions are what make open source great. Please read [`CONTRIBUTING.md`](./CONTRIBUTING.md) and our [`CODE_OF_CONDUCT.md`](./CODE_OF_CONDUCT.md) before opening a PR.

1. **Pick an issue** from the lowest open [milestone](https://github.com/Delivery-Plus0/delivery-plus/milestones) whose **Depends on** issues are closed. Comment on it to claim it, and wait to be assigned. If it says **decision** and no comment records one, ask first.
2. **Fork the repo** and branch from `dev`: `feat/<short-name>` or `fix/<short-name>`.
3. **One issue per pull request.** Keep unrelated fixes for their own PR.
4. **Add a test for every acceptance criterion.** Run `npm run verify`, and the E2E stack for service behaviour.
5. **Update the docs in the same PR:** the OpenAPI spec, `docs/services/*.md` and `.project-context/16-current-state.md`.
6. **Open the PR against `dev`** with `Closes #N` and a Conventional title (`feat(auth): …`, `fix(dispatch): …`), and fill in the template.
7. **Reply to every review comment**, push the fixes, then re-request a review. Only a merged PR with all checks green counts as done.

Found a security issue? Please follow the process in [`SECURITY.md`](./SECURITY.md) instead of opening a public issue.

### Contributors

Thanks to everyone who has contributed to Delivery Plus. The graph updates itself as new contributions are merged.

<a href="https://github.com/Delivery-Plus0/delivery-plus/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=Delivery-Plus0/delivery-plus" alt="Contributors to Delivery Plus">
</a>

See the [contribution activity](https://github.com/Delivery-Plus0/delivery-plus/graphs/contributors) and the [commit history](https://github.com/Delivery-Plus0/delivery-plus/commits/dev) for each contributor's share.

## <img src="./assets/icons/license.png" width="26" valign="middle"> License

Distributed under the **MIT License**. See [`LICENSE`](./LICENSE) for details.

---

<p align="center">
  <img src="./assets/icon.png" width="20" valign="middle">
  Made by the Delivery Plus team
</p>

---

## delivery-plus-driver-app-dev

Kaynak: `delivery-plus-driver-app-dev/README.md`

<p align="center">
  <img src="./identity/app-icon.png" alt="Delivery Plus app icon" width="72">
  &nbsp;&nbsp;
  <img src="./identity/delivery-plus-logo.png" alt="Delivery Plus" width="300">
</p>

<h1 align="center">Delivery Plus Driver App</h1>

<p align="center">Go online, receive deliveries automatically and take each order from the restaurant to the customer.</p>

<p align="center">
  <strong>DELIVERY PLUS</strong>
  &nbsp; × &nbsp;
  <a href="https://expo.dev"><img src="https://img.shields.io/badge/Expo-57-000020?logo=expo&logoColor=white" alt="Built with Expo 57"></a>
</p>

<p align="center">
  <a href="https://github.com/Delivery-Plus0/delivery-plus-driver-app"><img src="https://img.shields.io/badge/GitHub-Driver%20App-181717?logo=github&logoColor=white" alt="Driver app on GitHub"></a>
  <img src="https://img.shields.io/badge/React%20Native-0.86-20232A?logo=react&logoColor=61DAFB" alt="React Native 0.86">
  <img src="https://img.shields.io/badge/TypeScript-6-3178C6?logo=typescript&logoColor=white" alt="TypeScript">
  <img src="https://img.shields.io/badge/Android%20%7C%20iOS%20%7C%20Web-ready-2E7D32" alt="Android, iOS and web">
</p>

Built with **Expo 57 / React Native 0.86 / Expo Router / TypeScript**, on the same foundation as the [customer app](https://github.com/Delivery-Plus0/delivery-plus-customer-app): API client, session handling, `useResource` cache and polling, UI kit, lint and test setup. It talks only to the Delivery Plus API gateway; the backend lives in [Delivery-Plus0/delivery-plus](https://github.com/Delivery-Plus0/delivery-plus) (issue #99).

## Screens

<!-- Generated from the app's web build (screens in docs/screens); regenerate rather than edit by hand. -->
<table>
<tr>
<td align="center"><b>English</b></td>
<td align="center"><b>العربية</b></td>
</tr>
<tr>
<td align="center"><img src="docs/screens/tour-en.webp" width="260" alt="Every screen of the app in turn, in English"></td>
<td align="center"><img src="docs/screens/tour-ar.webp" width="260" alt="كل شاشات التطبيق بالترتيب، بالعربية"></td>
</tr>
<tr>
<td align="center"><a href="docs/screens/en/01-welcome.md">▶ Walk through, screen by screen</a></td>
<td align="center"><a href="docs/screens/ar/01-welcome.md">▶ جولة شاشة بشاشة</a></td>
</tr>
</table>

12 screens in a phone frame, in English and Arabic (right to left), from the web build with sample data. Each one has its own page with **Previous / Next**; all of them are in the [gallery](docs/screens/README.md). Photos: [Unsplash](https://unsplash.com/license).

## Features (MVP)

| Area | What works | Backend contract |
| --- | --- | --- |
| Navigation | Tabs: **Today** (status, current job or what to do next), **History**, **Wallet**, **Profile** (email, vehicle, sign out). History and Wallet say "coming soon" until their backend exists (#142, #145/#146); they never show invented trips or money | — |
| Account | Sign up as a driver; sign in (DRIVER accounts only; other roles are refused before a session is stored) | `POST /api/auth/register`, `/login` |
| Vehicle | First-use vehicle registration | `GET /api/drivers/me` (404 → register), `POST /api/drivers/register` |
| Availability | Go online / offline; "On a delivery" while busy (the backend frees the driver on completion) | `POST /api/drivers/me/online`, `/me/offline` |
| Current job | Step progress (to restaurant → picked up → on the way → delivered), pickup (restaurant, address) and drop-off (address, notes) each with a **Directions** hand-off to the maps app, items and total; polled every 5 s while on shift. Offline, the Today tab explains how to get jobs | `GET /api/deliveries/me/current` (204 → waiting) |
| Actions | One button for the next step: picked up → start delivery → mark as delivered. Each step is one-way, so an in-app dialog asks first (retry-safe on the server) | `POST /api/deliveries/:id/pickup|start|complete` |
| Location | While on a delivery (assigned → in transit) the app sends its position every 10 s, foreground only; the card shows whether sharing works or permission is off | `POST /api/tracking/location` |

Deliveries are assigned by the backend (automatic dispatch), so there is no "accept" step in this MVP. Not yet built: background location, push notifications, earnings.

## Getting started

Requirements: Node.js 22 and the backend dev stack (gateway on `http://localhost:3000`).

```bash
cp .env.example .env.local     # EXPO_PUBLIC_API_BASE_URL=http://localhost:3000
npm ci
npm run web                    # or: npm start  (Expo Go / emulator)
```

Demo driver (after `npm run seed` in the backend): `driver@example.com` / `password123`. On the E2E stack (`:3100`): `qa.driver@delivery-plus.test`.

Optional, development only: `EXPO_PUBLIC_FIXED_LOCATION=30.0444,31.2357` makes the app report that position instead of asking the device (useful on web; the E2E build sets it). Leave it unset in release builds.

## Project structure

```text
src/
├── app/            Expo Router screens: (auth) welcome·sign-in·sign-up, (app)/(tabs) home = Today (vehicle, status, current job), history, wallet, profile
├── components/     UI kit shared with the customer app (cards, buttons, form inputs, alerts, state views) + dialog.tsx (in-app confirmation, driver-only until the shared kit #155)
├── services/       API client (api.ts), session, auth, drivers (profile, online/offline), deliveries (current, actions), location + tracking
├── state/          driver.ts: useMyDriver, useCurrentDelivery and the actions that update the cache
├── hooks/          useResource (cache, polling, in-flight dedupe), useLocationSharing, theme hooks
├── utils/          driver-status (labels, toggle rules, next action, confirmations), delivery-steps (job progress), maps (directions link), location-sharing (send loop, rules), formatting, login errors (unit-tested)
└── test/           Test setup
```

## Testing

| Level | Command |
| --- | --- |
| Typecheck | `npm run typecheck` |
| Lint (zero warnings) | `npm run lint` |
| Unit tests (vitest) | `npm test` |
| UI / E2E (Maestro, against the backend's isolated E2E stack) | `npm run e2e:smoke -- --build`, `npm run e2e:all -- --headless` |

See [e2e/README.md](e2e/README.md) for the suites, test data and how to run them.

## CI, branches and contributing

CI runs typecheck, lint, unit tests and a web export; the E2E workflow runs the Maestro smoke suite on every PR (everything nightly); the Security workflow runs CodeQL, `npm audit` and a Trivy filesystem/secret scan. `dev` is the default branch, `testing` and `main` follow the backend's model. See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## License

See [LICENSE](LICENSE).

---

## delivery-plus-infra-dev

Kaynak: `delivery-plus-infra-dev/README.md`

# delivery-plus-infra

The **dev environment** of Delivery Plus on AWS: one EC2 instance with a **static IP** runs the whole backend (the gateway and 12 services, Postgres, Redis, Kafka, Zookeeper) in Docker Compose, behind Caddy with automatic HTTPS. It also serves the customer, driver and restaurant web apps. Jenkins builds, tests and deploys it.

- **Terraform** creates the AWS side: network, EC2 + Elastic IP + EBS data volume, S3 buckets, ECR, IAM.
- **Ansible** configures the hosts and deploys releases.
- **Jenkins** runs the pipelines: lint and test, Terraform plan/apply, Ansible, build and deploy, stop/start.
- **No AWS-managed data services:** Kafka, Postgres and Redis are containers whose data lives on the EBS volume. AWS provides only EC2, EBS, S3 and ECR.

```mermaid
flowchart LR
    apps[Apps and browsers] -->|https://api.&lt;ip&gt;.sslip.io| caddy
    subgraph app[App host · t3.large · static IP]
        caddy[Caddy] --> gw[API gateway] --> svc[12 services]
        svc --> pg[(Postgres)] & rd[(Redis)] & kf[(Kafka)]
        caddy --> web[Web apps]
    end
    svc -->|instance role| s3[(S3 media + documents)]
    subgraph ci[Jenkins host]
        jk[Jenkins]
    end
    jk -->|images| ecr[(ECR)] -->|pull| app
    jk -->|Terraform| aws[(AWS)]
    jk -->|Ansible over SSH| app
```

## Contents

```
terraform/
  bootstrap/            state bucket (once per account)
  modules/              network · host (EC2, Elastic IP, data volume, role) · app-storage (S3) · ecr
  stacks/platform/      VPC, ECR, deploy key, Jenkins host — applied by an admin
  stacks/dev/           app host with static IP, S3 buckets, app role — applied by Jenkins
ansible/
  inventories/dev/      dynamic inventory from EC2 tags, group_vars
  roles/                common · docker · data_volume · app_host · app_deploy · jenkins
  playbooks/            site · jenkins · app · deploy
compose/
  docker-compose.ec2.yml   overlay on the backend's own compose files (ECR images, Kafka, Caddy, data volume)
jenkins/
  controller/           Jenkins image (LTS + plugins + Docker CLI)
  pipelines/            ci · terraform · ansible · deploy · power
scripts/                build-images, smoke-test, env-info, tf-init, caddy-routes
tests/                  compose rules, template rendering, web routes, EC2 descriptions (+ terraform/**/tests)
ci/tools.Dockerfile     the tools image every pipeline runs in
docs/                   architecture, bootstrap, pipelines, configuration, runbook
```

## Docs

| | |
| --- | --- |
| [Architecture](docs/architecture.md) | Diagrams of AWS and the app host, the security decisions, why two Terraform stacks |
| [First-time setup](docs/bootstrap.md) | From an empty AWS account to a running environment |
| [Pipelines](docs/pipelines.md) | The Jenkins jobs, what each checks and deploys, credentials |
| [Configuration](docs/configuration.md) | Every environment variable and where it comes from; common changes |
| [Runbook](docs/runbook.md) | Logs, Kafka, database, rollback, stop/start, certificates, secrets, backups, teardown, cost |

## Checks

```bash
make lint test          # everything CI runs (needs the tools; or:)
make docker-check       # the same, inside ci/tools.Dockerfile
```

The Terraform tests run plan-only with fake credentials, so they need no AWS account.

## Rules

- This repository is **public**. Secrets are generated on the hosts and never committed: no `.env`, keys, tfvars or state.
- Changes go through a pull request to `dev`, with CI green.
- MIT licensed, like the rest of Delivery Plus: see [LICENSE](LICENSE).
- The backend's business rules aren't configured here; the environment runs the backend as committed.

---

## delivery-plus-obs-agent-dev

Kaynak: `delivery-plus-obs-agent-dev/README.md`

<div align="center">

<img src="assets/logo.png" alt="Delivery Plus Observability Agent" width="620" />

<br/>

**A lightweight, dependency-free log agent that ships your Docker logs to any OTLP backend.**

<br/>

[![Go](https://img.shields.io/badge/Go-stdlib%20only-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://go.dev/)
[![OpenTelemetry](https://img.shields.io/badge/OpenTelemetry-OTLP%2FHTTP-425CC7?style=for-the-badge&logo=opentelemetry&logoColor=white)](https://opentelemetry.io/)
[![Docker](https://img.shields.io/badge/Docker-Compose-2496ED?style=for-the-badge&logo=docker&logoColor=white)](https://www.docker.com/)
[![Grafana](https://img.shields.io/badge/Grafana-Dashboards-F46800?style=for-the-badge&logo=grafana&logoColor=white)](https://grafana.com/)
[![Prometheus](https://img.shields.io/badge/Prometheus-Metrics-E6522C?style=for-the-badge&logo=prometheus&logoColor=white)](https://prometheus.io/)

[![Status](https://img.shields.io/badge/phase-1%20MVP-0A50FF?style=flat-square)](#status-phase-1-docker-compose-mvp)
[![Tests](https://img.shields.io/badge/tests-verified%20with%20platform%20limits-orange?style=flat-square&logo=githubactions&logoColor=white)](#status-phase-1-docker-compose-mvp)
[![TLS](https://img.shields.io/badge/TLS%20%2F%20mTLS-supported-success?style=flat-square&logo=letsencrypt&logoColor=white)](#how-it-behaves)
[![Redaction](https://img.shields.io/badge/redaction-best--effort-informational?style=flat-square&logo=hackthebox&logoColor=white)](#how-it-behaves)
[![License](https://img.shields.io/badge/license-TBD-lightgrey?style=flat-square&logo=opensourceinitiative&logoColor=white)](#)

<!-- Replace OWNER/REPO with your GitHub path to enable the live badges -->
[![GitHub stars](https://img.shields.io/github/stars/OWNER/REPO?style=social&logo=github)](https://github.com/OWNER/REPO/stargazers)
[![GitHub forks](https://img.shields.io/github/forks/OWNER/REPO?style=social&logo=github)](https://github.com/OWNER/REPO/network/members)
[![GitHub issues](https://img.shields.io/github/issues/OWNER/REPO?style=social&logo=github)](https://github.com/OWNER/REPO/issues)

<br/>

[**Quick start**](#quick-start) &nbsp;•&nbsp;
[**Configuration**](#configuration) &nbsp;•&nbsp;
[**How it behaves**](#how-it-behaves) &nbsp;•&nbsp;
[**Limitations**](#known-limitations--todo) &nbsp;•&nbsp;
[**AI Investigator**](docs/ai-investigator.md) &nbsp;•&nbsp;
[**Architecture**](#architecture)

</div>

---

## Overview

Custom Go log agent: **Collect → Parse → Normalize → Enrich → Redact → Batch/Buffer → Export (OTLP)**.
Standard library only (no third-party modules). The module path `github.com/delivery-plus/obs-agent`
is a placeholder; rename it in `go.mod` and the imports if needed.

```mermaid
flowchart LR
    A[Collect] --> B[Parse] --> C[Normalize] --> D[Enrich] --> E[Redact] --> F[Batch / Buffer] --> G[Export OTLP]
    style A fill:#0A50FF,color:#fff,stroke:none
    style G fill:#0A50FF,color:#fff,stroke:none
```

## Status (Phase 1, Docker Compose MVP)

| Area | State |
|---|---|
| `model`, `parse`, `normalize`, `enrich`, `redact`, `config` | Existing tests pass in the 2026-10-09 full Go test run |
| `source` (Docker json-file tailer, rotation handling, checkpoints) | Three existing rotation/removal tests fail on Windows due to open-file rename/delete semantics; see verification report |
| `queue`, `batch`, `export` (OTLP/HTTP JSON, TLS/mTLS, bearer token, gzip, retry), `metrics`, `health`, `pipeline` | Existing tests pass in the 2026-10-09 full Go test run |
| `ai-investigator` (incident API, Loki/Prometheus clients, redaction, bounded AI adapter, file store) | Focused tests pass; deterministic HTTP test servers only |
| `cmd/agent`, `cmd/investigator`, Go build and vet | Build and `go vet ./...` pass on 2026-10-09 |
| `Dockerfile`, `deploy/compose` | Written; YAML/JSON parse-checked; cert script **executed** (chain, SAN, mTLS handshake verified with openssl); stack **never started** |
| P2 Kubernetes, P3 traces (Tempo) | Not started (see architecture diagram) |

**Verification caveat:** the original static-only verification described in [VERIFICATION_REPORT.md](VERIFICATION_REPORT.md)
predates the available Go toolchain. On 2026-10-09, `go build ./...`, `go vet ./...`, focused investigator tests,
and both default/profile Compose configuration checks passed. `go test ./...` ran all packages but three
`internal/source` file-rotation/removal tests fail on Windows because the OS does not permit renaming/deleting
files while a tailer has them open; all other packages passed. `go test -race` could not run because this Windows
environment has CGO disabled and no C compiler. The Compose stack itself has not been started.

## Quick start

```sh
make test                       # gofmt check + go vet + go test -race -count=1
make flaky bench fuzz           # repeat timing-sensitive tests, per-record benchmark, 30s fuzz runs
cd deploy/compose
cp .env.example .env
sh certs/gen-certs.sh           # dev CA, server/client certs, ingest token
docker compose --profile demo up -d --build
# Grafana: http://127.0.0.1:3000  (admin / GRAFANA_ADMIN_PASSWORD), dashboard "Observability agent health"
```

## Configuration

All settings are `OBS_*` environment variables, listed with defaults in `internal/config/config.go`.
Required: `OBS_OTLP_ENDPOINT` (must be `https://`; plain `http://` needs `OBS_OTLP_INSECURE=true`).
Secrets come from env or files (`OBS_OTLP_TOKEN_FILE` is re-read when it changes, so tokens can be rotated).

## How it behaves

- **Source.** Reads `/var/lib/docker/containers/<id>/<id>-json.log` from a read-only mount; no Docker socket.
  Service name comes from the `com.docker.compose.service` label in `config.v2.json`.
  Containers present at the first scan honor `OBS_START_AT`; containers created later are read from line 1.
- **Rotation.** Detected by inode; the old file is drained first, then the new one is read from the start.
- **Checkpoints.** Stored in `OBS_STATE_DIR/checkpoints.json` (atomic write, fsync). A checkpoint is the
  position of lines *handed to the pipeline*, not lines the backend acknowledged. After a crash,
  records that were still in the queue are lost.
- **Back-pressure.** The queue is bounded. With `OBS_QUEUE_POLICY=block` (default) tailers pause, and Docker keeps
  the data on disk until its own rotation removes it; containers are never blocked. With `drop_newest`,
  overflow is dropped and counted.
- **Retries.** Exponential backoff with jitter, honoring `Retry-After`. 4xx other than 408/429/401/403 is
  treated as permanent and the batch is dropped and counted. `OBS_RETRY_MAX=0` retries until shutdown.
- **Shutdown.** On SIGTERM: stop reading, drain the queue for up to `OBS_SHUTDOWN_TIMEOUT`, push final metrics.
- **Redaction.** Best-effort pattern matching on body, attributes and resource attributes, before export.
  It cannot catch every secret.
- **Self-metrics.** `obs_agent_*` metrics are pushed over the same authenticated OTLP channel and are also
  served on `OBS_HTTP_ADDR` (default `127.0.0.1:9464`: `/healthz`, `/readyz`, `/metrics`).

## Known limitations / TODO

- **Redaction is per record.** A PEM private key is spread over many log lines and Docker emits one record per
  line, so only the `-----BEGIN ... PRIVATE KEY-----` line is scrubbed; the base64 body lines are not. The same holds
  for any secret split across records (Docker also splits messages over 16 KiB). Keep key material out of logs.
  Secrets containing spaces, quotes or `/`/`@` (in URL passwords) are only partly matched. The `secret_kv` rule can
  leave a stray `]` after a replaced value.
- Plain-text severity is a heuristic on the first 96 bytes ("... info ..." in an error line is read as INFO).
  Numeric levels (pino/bunyan `"level":30`) are not mapped; they stay an attribute and severity is unspecified.
- **Memory bound** is `OBS_QUEUE_SIZE` records, not bytes; the worst case is `QUEUE_SIZE x MAX_LINE_BYTES`
  (8192 x 256 KiB). Lower `OBS_MAX_LINE_BYTES` for tighter bounds. Compose sets `mem_limit: 256m` and `GOMEMLIMIT`.
- Export batches are capped at about 4 MiB estimated (`maxBatchBytes`) so they stay under the collector's 8 MiB limit.
  JSON escaping of `<`, `>`, `&` and control characters can expand a body up to 6x.
- A 4xx (other than 408/429/401/403) drops the whole batch. Loki rejecting one over-old entry
  (`reject_old_samples_max_age`, default 1 week; relevant with `OBS_START_AT=beginning`) or an over-long line can
  therefore cost a batch. Watch `obs_agent_records_dropped_total{reason="export_failed"}`.
- Reading Docker's root-owned logs: uid 0 owns them (mode 0640), so a normal host needs **no** capability even with
  `cap_drop: ALL`. With `userns-remap`, rootless Docker, or a non-root user, add `DAC_READ_SEARCH` (or a group/ACL);
  on SELinux hosts the bind mount may additionally need a label option. Not verified on a real host.
- Dev certificate keys are world-readable (0644) so non-root containers can read them. Use 0400/0440 and a proper
  CA in production. The compose file mounts each cert file individually so the agent never sees `ca.key` or the
  collector's `server.key`; rotate the token file in place (a `mv` replacement breaks a single-file bind mount).
- TLS minimum is 1.2 (both ends are under your control, so 1.3 is a reasonable hardening).
- `ObsAgentNotExporting` relies on `absent()`: agent metrics use the same channel as logs, so if the collector is
  unreachable the series disappears (collector `metric_expiration`, 5 m).

- Delivery is best-effort (no zero-loss guarantee); there is no disk buffer yet.
- Docker splits messages over 16 KiB into several entries; they are exported as separate records.
- Docker's log files are root-owned, so the container runs as root with all capabilities dropped, a read-only
  root filesystem and a read-only log mount. A non-root setup needs a group/ACL on the host log directory.
- One shared ingest token = one tenant. Per-environment authorization (e.g. Loki `X-Scope-OrgID`) is not implemented.
- Collector/Loki/Prometheus/Grafana image tags in the compose file are pinned to older releases for
  reproducibility; bump them after checking release notes. Collector option names (`bearertokenauth`
  `filename`, `max_request_body_size`) should be verified against the version you deploy.
- Dev certificates are for local use only.

## AI Incident Investigator (optional)

An independent, read-only Go service can investigate incidents using the configured Loki and Prometheus APIs. It does not run in the agent's log ingestion path; it can be started separately with `docker compose --profile investigator ...`. By default it produces a deterministic, evidence-linked report. An OpenAI-compatible model can be configured optionally. See [AI Investigator documentation](docs/ai-investigator.md) for setup, API examples, data limits, and security details.

## Architecture

Diagram (`.drawio`, plus an `.xml` copy) and notes are in `docs/architecture/`.

---

<div align="center">

Made by the **Delivery Plus** team

[![Go](https://img.shields.io/badge/-Go-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![Docker](https://img.shields.io/badge/-Docker-2496ED?style=flat-square&logo=docker&logoColor=white)](https://www.docker.com/)
[![OpenTelemetry](https://img.shields.io/badge/-OpenTelemetry-425CC7?style=flat-square&logo=opentelemetry&logoColor=white)](https://opentelemetry.io/)
[![Grafana](https://img.shields.io/badge/-Grafana-F46800?style=flat-square&logo=grafana&logoColor=white)](https://grafana.com/)
[![GitHub](https://img.shields.io/badge/-GitHub-181717?style=flat-square&logo=github&logoColor=white)](https://github.com/)

</div>

---

## delivery-plus-restaurant-app-dev

Kaynak: `delivery-plus-restaurant-app-dev/README.md`

<p align="center">
  <img src="./identity/app-icon.png" alt="Delivery Plus app icon" width="72">
  &nbsp;&nbsp;
  <img src="./identity/delivery-plus-logo.png" alt="Delivery Plus" width="300">
</p>

<h1 align="center">Delivery Plus Restaurant App</h1>

<p align="center">Manage kitchen orders, menu availability and restaurant status from one dashboard.</p>

<p align="center">
  <strong>DELIVERY PLUS</strong>
  &nbsp; × &nbsp;
  <a href="https://expo.dev"><img src="https://img.shields.io/badge/Expo-57-000020?logo=expo&logoColor=white" alt="Built with Expo 57"></a>
</p>

<p align="center">
  <a href="https://github.com/Delivery-Plus0/delivery-plus-restaurant-app"><img src="https://img.shields.io/badge/GitHub-Restaurant%20App-181717?logo=github&logoColor=white" alt="Restaurant app on GitHub"></a>
  <img src="https://img.shields.io/badge/React%20Native-0.86-20232A?logo=react&logoColor=61DAFB" alt="React Native 0.86">
  <img src="https://img.shields.io/badge/TypeScript-6-3178C6?logo=typescript&logoColor=white" alt="TypeScript">
  <img src="https://img.shields.io/badge/Android%20%7C%20iOS%20%7C%20Web-ready-2E7D32" alt="Android, iOS and web">
</p>

Built with **Expo 57 / React Native 0.86 / Expo Router / TypeScript**, web-first (desktop and narrow browser widths), on the same foundation and design system as the [customer app](https://github.com/Delivery-Plus0/delivery-plus-customer-app) and the [driver app](https://github.com/Delivery-Plus0/delivery-plus-driver-app): API client, session handling, `useResource` cache and polling, UI kit and theme, lint and test setup. It talks only to the Delivery Plus API gateway; the backend lives in [Delivery-Plus0/delivery-plus](https://github.com/Delivery-Plus0/delivery-plus) (issue #100).

## Screens

<!-- Generated from the app's web build (screens in docs/screens); regenerate rather than edit by hand. -->
<table>
<tr>
<td align="center"><b>English</b></td>
<td align="center"><b>العربية</b></td>
</tr>
<tr>
<td align="center"><img src="docs/screens/tour-en.webp" width="640" alt="Every screen of the app in turn, in English"></td>
<td align="center"><img src="docs/screens/tour-ar.webp" width="640" alt="كل شاشات التطبيق بالترتيب، بالعربية"></td>
</tr>
<tr>
<td align="center"><a href="docs/screens/en/01-sign-in.md">▶ Walk through, screen by screen</a></td>
<td align="center"><a href="docs/screens/ar/01-sign-in.md">▶ جولة شاشة بشاشة</a></td>
</tr>
</table>

10 screens in a tablet frame, in English and Arabic (right to left), from the web build with sample data. Each one has its own page with **Previous / Next**; all of them are in the [gallery](docs/screens/README.md). Photos: [Unsplash](https://unsplash.com/license).

## Features (MVP)

| Area | What works | Backend contract |
| --- | --- | --- |
| Account | Sign in (RESTAURANT_OWNER accounts only; other roles are refused before a session is stored). Owner accounts are provisioned by the backend | `POST /api/auth/login` |
| Restaurants | The owner's restaurants; opens the first one taking orders, with a picker when there are several | `GET /api/restaurants/me` (#59, scoped to the token) |
| Order board | Lanes *New orders* (CONFIRMED), *In the kitchen* (PREPARING), *Ready for pickup*; items, totals and age per order; other orders on request; polled every 10 s, pull to refresh | `GET /api/orders/restaurant/:restaurantId` (owner role + ownership) |
| Kitchen actions | One button per order: *Start preparing* → *Ready for pickup*. Ready triggers automatic dispatch; there is no dispatch screen | `PATCH /api/orders/:id/status` (`PREPARING`, `READY_FOR_PICKUP`) |
| Restaurant status (Menu tab) | *Open / Busy / Closed*; locked while an admin has the restaurant SUSPENDED | `PATCH /api/restaurants/:id/status` |
| Item availability (Menu tab) | The menu by category; each item *Available / Sold out* with one toggle | `GET /api/menus/restaurants/:id/menu`, `PATCH /api/menus/menu-items/:id/availability` |

Payment owns `CONFIRMED`; the app never offers payment, cancellation or driver assignment. Not yet built: menu editing (prices, new items, images), opening hours, order pagination beyond the newest 50. Backend gap: owners can still set or lift `SUSPENDED` through the API (delivery-plus #125); the app doesn't offer it.

## Getting started

Requirements: Node.js 22 and the backend dev stack (gateway on `http://localhost:3000`).

```bash
cp .env.example .env.local     # EXPO_PUBLIC_API_BASE_URL=http://localhost:3000
npm ci
npm run web
```

Demo owner (after `npm run seed` in the backend): see the backend seed output. On the E2E stack (`:3100`): `qa.restaurant@delivery-plus.test`.

## Project structure

```text
src/
├── app/            Expo Router screens: (auth)/login, (app)/(tabs)/home (Orders board) and menu (status + availability); (app)/_layout guards the owner role
├── components/     UI kit shared with the customer and driver apps (screen, cards, badges, buttons, inputs, alerts, state views) + restaurant-order-card, restaurant-picker
├── services/       API client (api.ts), session, auth, restaurants (owner's restaurants), restaurant-orders (list, status), menus (menu, availability)
├── state/          restaurant.ts: shared restaurant selection, useRestaurantOrders (polling), useRestaurantMenu, advanceOrder, setItemAvailability, setRestaurantStatus; resource-cache
├── hooks/          useResource (cache, polling, in-flight dedupe), theme hooks
├── utils/          order-status (labels, lanes, next kitchen step, restaurant selection), availability (owner statuses, menu grouping), formatting, login errors (unit-tested)
└── test/           Test setup
```

## Testing

| Level | Command |
| --- | --- |
| Typecheck | `npm run typecheck` |
| Lint (zero warnings) | `npm run lint` |
| Unit tests (vitest) | `npm test` |
| Web export | `npm run export:web` |
| UI / E2E (Maestro, against the backend's isolated E2E stack) | `npm run e2e:smoke -- --build --headless`, `npm run e2e:all -- --headless` |

See [e2e/README.md](e2e/README.md) for the suites, test data and how to run them.

## CI, branches and contributing

CI runs typecheck, lint, unit tests and a web export; the E2E workflow runs the Maestro smoke suite on every PR (everything nightly); the Security workflow runs CodeQL, `npm audit` and a Trivy filesystem/secret scan. `dev` is the default branch, `testing` and `main` follow the backend's model. See [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## License

See [LICENSE](LICENSE).

---

## delivery-plus-website-dev

Kaynak: `delivery-plus-website-dev/README.md`

# Delivery Plus website

A static showcase site for Delivery Plus: plain HTML, CSS and JavaScript, no build step and no framework.

## View it

Open `index.html` in a browser, or serve the folder:

```bash
npx serve website        # or: python -m http.server -d website
```

Fonts load from Google Fonts. Without a network connection the page falls back to system fonts.

## What's inside

| Path | What it is |
| --- | --- |
| `index.html` | The page: hero, the story of one order, the apps and the gallery, Arabic, engineering, status and stack |
| `css/site.css` | Styles. Brand tokens come from the apps' `BRANDING.md` |
| `js/site.js` | Story player, gallery filters, lightbox, English/Arabic switch, navigation |
| `js/screens.js` | Generated: every screenshot with its caption and how it was reached |
| `assets/screens/` | Generated: the 103 real screenshots, copied unchanged |
| `assets/brand/` | Generated: the official `logo.png` and `icon.png` from the backend repository |
| `scripts/sync-screens.mjs` | Copies the screenshots and brand files, and writes `js/screens.js` |

## Refresh the screenshots

The screenshots come from `../artifacts/delivery-plus-ui-screenshots/` (see its README for how they were captured). After a new capture, run:

```bash
cd website
node scripts/sync-screens.mjs
```

## Rules this site follows

- **Real screenshots only.** Images are copied byte for byte from the capture; no mockups and no edited pixels. The phone and laptop frames are CSS drawn around the images.
- **The official logo.** `logo.png` and `icon.png` are used as they are: never redrawn or recolored, and only on light backgrounds. No light-on-dark version of the wordmark exists, so the site is light only.
- **Honest claims.** The Status section says what is simulated or missing: payments, SMS, push notifications, payouts and native device testing.

---
# sevkivo-new

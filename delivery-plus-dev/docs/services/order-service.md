# Order Service

## Purpose
Coordinates the ordering lifecycle and emits/consumes order payment and delivery events.

## Main REST endpoints
From `services/order-service/src/controllers/orders.controller.ts`:

- `POST /orders` – create an order from the current cart, optionally accepting an `Idempotency-Key` header for retry-safe creation
- `GET /orders` – list the current user’s orders
- `GET /orders/restaurant/:restaurantId` – list orders for a restaurant (owner only)
- `GET /orders/:id` – fetch an order by ID
- `PATCH /orders/:id/status` – transition status with role checks

## Idempotent order creation
`POST /orders` supports an optional `Idempotency-Key` header. The key is scoped to the authenticated customer and used to prevent duplicate order creation on client retry or network timeout.

Behavior:
- If the same customer retries the same key, the original order is returned instead of creating another order.
- If the request races with another request using the same customer+key, the first successful write wins; the losing request replays the stored order.
- Reusing the same key for a different cart or order is treated as a conflict and cannot silently alias to a different order.
- The key must be a visible ASCII string up to 255 characters; a UUID is the recommended format.

This is enforced in the application layer and backed by a database uniqueness rule on `(customerId, idempotencyKey)` where the key is not null.

## Delivery address

Every new order carries a drop-off address, **copied at checkout and never updated afterwards**: `deliveryAddress`, `deliveryNotes`, `deliveryLatitude`, `deliveryLongitude`.

- `POST /orders` accepts an optional JSON body (`CreateOrderDto`): `deliveryAddress` (≤ 500 chars, trimmed), `deliveryNotes`, and `deliveryLatitude` + `deliveryLongitude` (only together, and only with an address).
- Without `deliveryAddress`, the customer's profile address is used. It is read from user-service `GET /users/me` with the customer's own token.
- No address in either place → `400 A delivery address is required…`. Nothing is created and the cart is kept.
- Editing the profile later does not change placed orders. An idempotent retry returns the original order and its original address.
- Orders created before migration `003-order-delivery-address` have `null` address columns.

## Restaurant delivery area (#209)

At checkout, order-service fetches the restaurant's current public record from restaurant-service. After checking that it is OPEN and resolving the checkout address, it compares the restaurant and drop-off coordinates with the shared haversine distance helper. If both coordinate pairs exist and the distance exceeds the restaurant's effective `deliveryRadiusKm`, checkout returns `409 OutOfDeliveryArea` with `distanceKm` and `maxRadiusKm` rounded to two decimals. The restaurant coordinates are never accepted from the customer as a source of restaurant location.

For compatibility, the check is skipped if either the restaurant or drop-off has no coordinates; this closes when customer-app #54 sends coordinates and restaurant/order flow #208 makes location mandatory at submit. A rejected request creates no order/outbox event and does not clear the cart. Delivery fees remain flat and are not distance-based.

## Restaurant availability at checkout (#286)

Only an **OPEN** restaurant takes new orders (owner decision, [restaurant availability](../business/restaurant-availability.md)). Checkout reads the restaurant's current status after the cart is validated and before the address check:

| Status | Response | `details` |
| --- | --- | --- |
| `BUSY` | `409 RestaurantBusy`: busy right now, try again in a few minutes | `{ restaurantStatus: 'BUSY' }` |
| `CLOSED`, `SUSPENDED` | `409 RestaurantClosed` | `{ restaurantStatus }` |

A refused checkout creates no order, outbox event or payment and keeps the cart, so the customer can order once the restaurant reopens.

## Order outcomes and payment status (#143)

Every order that ends unsuccessfully says who ended it and why, recorded **with** the status change (same compare-and-set), never worked out by clients:

| End | `cancelledBy` | `cancellationReason` |
| --- | --- | --- |
| Declined payment → FAILED | `PAYMENT` | Your payment was declined, so the order was not placed. |
| Customer cancels | `CUSTOMER` | You cancelled this order. |
| Restaurant owner cancels | `RESTAURANT` | The restaurant cancelled this order. (+ `: <reason>` when the owner sends `reason`, ≤ 200 chars) |
| Platform cancels (ADMIN-role callers: delivery-service, support) | `SYSTEM` | Delivery Plus cancelled this order. (+ optional reason) |

`paymentStatus` (`PENDING` / `COMPLETED` / `FAILED` / `REFUNDED`) is recorded from the payment events this service consumes. It never moves backwards and is independent of the order status. `REFUNDED` (from `payment.refunded`, #56) is final.

## Cancellation window (#53)

Who may cancel, by the order's status, is enforced here for every caller (`cancellationRefusal` in `order-transition-rules.ts`; rules in [cancellation-and-refunds.md](../business/cancellation-and-refunds.md)):

- **Customer:** only while `CREATED`, `PAYMENT_PENDING` or `CONFIRMED`; later it's a 409.
- **Restaurant owner:** only while `CONFIRMED` (reject, #154).
- **Admin:** any unfinished order, except once a driver is on it (`DRIVER_ASSIGNED`, `PICKED_UP`): then 409, cancel the delivery (`POST /deliveries/:id/cancel`). Services (`system:*` callers) may still sync it.
- Cancelling a `CANCELLED` order returns it unchanged.
- order-service also converges the order to `CANCELLED` from `delivery.cancelled`.

Migration 005 backfills only what the stored status proves: FAILED orders → `PAYMENT` and payment FAILED; PAYMENT_PENDING → payment PENDING; orders past CONFIRMED → payment COMPLETED. Older CANCELLED orders keep both unknown (null).

`GET /orders?status=active|completed|cancelled` filters the customer's list: `cancelled` covers CANCELLED and FAILED.

**Cancellation note (#151).** When a restaurant or the platform gives a reason, its own words are also stored as `cancellationNote` (varchar(200), migration 008), without the English lead-in. The note is sent on `order.cancelled` events, so the apps can show the reason in the reader's language with the note inside it. `cancellationReason` stays the English sentence.

## Restaurant operations (#154)

- **Rejecting an order:** a restaurant owner may cancel (reject) an order only while it is **CONFIRMED**, before preparing starts. From PREPARING on, it's a 409: "An order can only be rejected before you start preparing it."
  - The optional `reason` is recorded as "The restaurant cancelled this order: <reason>" (#143).
  - The reason travels on `order.cancelled` (`cancelledBy`, `cancellationReason`), and notification-service tells the customer.
  - A paid order is refunded in full automatically (#56); the order's `paymentStatus` becomes `REFUNDED`.
- **Customer first name:** copied at checkout from the customer's profile (`customerFirstName`) so the kitchen can call the order out. Only the first name, never the surname or contact data. A profile outage never blocks checkout (null).
- **Today summary:** `GET /orders/restaurant/:restaurantId/summary` (owner only) returns today's (Africa/Cairo calendar day):
  - `orders`, `active`, `delivered`, `cancelled` (includes failed);
  - `revenue`: the items subtotal of orders that weren't cancelled or failed, in EGP. The delivery fee isn't the restaurant's.

## Phone verification gate (#153)

With `PHONE_VERIFICATION_REQUIRED=true`, placing an order (`POST /orders`) needs a verified phone: the caller's user-service profile must have `phoneVerifiedAt`. Otherwise the answer is `403` with error code `PhoneNotVerified`, which the apps answer with the verification step. The gate is **off by default** everywhere, including production. Turn it on only together with a real SMS provider in user-service (`SMS_PROVIDER`); otherwise nobody could verify.

## Dependencies
- Reads the current cart from `cart-service`
- Validates restaurant ownership through signed HMAC internal-auth requests and reads restaurant status from `restaurant-service`
- Reads the customer's profile address from `user-service` when checkout sends none
- Responds to payment and delivery events via Kafka consumers
- Persists order data in PostgreSQL

## Events published/consumed
Published to `order.events`:
- order created
- order status updated / completion signals

Consumed from:
- `payment.events` – payment outcome updates
- `delivery.events` – delivery status updates

Order events are staged in a transactional outbox (`outbox_events`, migration 004) in the same transaction as the order insert or status compare-and-set, and published by the outbox relay (`OutboxRelay` from `shared`; `OUTBOX_RELAY_INTERVAL_MS`, default 500 ms, plus an immediate kick after each commit). An event is therefore published if and only if its order change committed, even across a crash or a Kafka outage (#98). Consumers use the shared `KafkaConsumerService`.

Status updates are idempotent when the requested status already matches the stored status. This is required because payment creation synchronizes `PAYMENT_PENDING` directly and also publishes a Kafka event; the event consumer may legitimately observe the same transition. Duplicate delivery of the same status event therefore returns the current order instead of producing a false 409 conflict.

## Required env vars
From `services/order-service/src/config/app-config.ts`:

- `DATABASE_URL`
- `JWT_SECRET`
- `CART_SERVICE_URL` (default: `http://localhost:3005`)
- `RESTAURANT_SERVICE_URL` (default: `http://localhost:3003`)
- `INTERNAL_AUTH_SECRET` (required in production; shared with restaurant-service)
- `INTERNAL_AUTH_SERVICE` (default: `order-service`)
- `USER_SERVICE_URL` (default: `http://localhost:3002`), used to read the customer's profile address at checkout
- `PAYMENT_SERVICE_URL` (default: `http://localhost:3007`), `DELIVERY_SERVICE_URL` (default: `http://localhost:3008`), `NOTIFICATION_SERVICE_URL` (default: `http://localhost:3011`), used by the Order 360 timeline (#217)
- `PHONE_VERIFICATION_REQUIRED` (default `false`), see the phone verification gate
- `KAFKA_BROKER` (used in Docker Compose as `kafka:29092`)
- `PORT` (default: `3006`)
- `NODE_ENV` (default: `development`)

## Admin routes (#212)

`GET /admin/orders` lists every order for staff holding `support.read`. The gateway publishes it as `GET /api/admin/orders`. Page pagination (`page`, `limit` capped at 100), explicit filters (`id`, `customerId`, `restaurantId`, `status` group) and `sort` (`createdAt:asc` | `createdAt:desc`, default desc). Guarded by the shared `PermissionsGuard`: a staff ADMIN without the permission gets 403, a SYSTEM token gets 401. Contract: `docs/openapi/admin.json`. See [ADR 002](../adr/002-admin-api.md).

## Order 360: the staff order view and timeline (#217)

`GET /admin/orders/:id` (staff with `support.read`) is the full staff view: items and prices, the internal fee split, the drop-off snapshot and the payment line. Names resolve in the admin app from the people and restaurant directories; this view carries ids and order-owned data only.

`GET /admin/orders/:id/timeline` (staff with `support.read`) is one merged, time-sorted list of everything that happened to the order. Each item is `{at, source, type, actor, details}`:

- **ORDER**: the `order_status_history` rows — one per transition, written in the same transaction as the compare-and-set that moved the order, with the actor (CUSTOMER, RESTAURANT, DRIVER, SYSTEM, STAFF), the person behind it when there was one, and the reason. `from` is null on the creation row.
- **PAYMENT**: payment-service's `GET /internal/payments/orders/:orderId/timeline` (SYSTEM token, ADR 001): every payment attempt, its outcome, and the refund.
- **DELIVERY**: delivery-service's `GET /internal/deliveries/orders/:orderId/timeline` (SYSTEM token): created, assignment (with the driver), pickup, completion, cancellation (with the platform's reason).
- **NOTIFICATION**: notification-service's `GET /internal/notifications/orders/:orderId/timeline` (SYSTEM token): the stage notifications, as types and times only — no message bodies.
- **STAFF_NOTE**: internal notes arrive with #219; until then no items carry this source.

A source that did not answer is listed in `unavailable`, never made up. History cannot be backfilled: orders that existed before #217 shipped have no rows.

## Orders today for the staff restaurant page (#214)
`GET /internal/orders/restaurants/:restaurantId/today` (internal; SYSTEM, restaurant-service only) counts the restaurant's orders created on the current **Cairo** calendar day (summer time included), cancelled and failed ones too.

## Notes
This is one of the central orchestration services: it owns the order state machine and bridges cart, payment, and delivery flows.

## Health and readiness

`GET /health`, `GET /health/live` and `GET /health/ready` are served from `services/order-service/src/controllers/health.controller.ts`.

- `GET /health` and `GET /health/live` are liveness checks: process health only, no dependency checks.
- `GET /health/ready` checks PostgreSQL (`SELECT 1` via the TypeORM connection). Kafka readiness (`kafka` check: shared producer connected and consumer group joined, via `KafkaProducerService.isReady()` / `KafkaConsumerService.isReady()`) is included in `GET /health/ready` (#8). A Kafka failure answers 503 `{ "status": "error", "checks": { "postgres": ..., "kafka": "error" } }` without leaking connection details.

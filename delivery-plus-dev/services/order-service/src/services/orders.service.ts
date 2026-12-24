import { Inject, Injectable, Logger, OnModuleInit } from '@nestjs/common';
import {
  BadRequestError,
  ForbiddenError,
  InvalidStateTransitionError,
  NotFoundError,
  OrderStatus,
  ORDER_TRANSITIONS,
  PaginatedResult,
  RestaurantStatus,
  UserRole,
  isTransitionAllowed,
  KafkaConsumerService,
  OrderEventType,
  PaymentEventType,
  PaymentEvent,
  DeliveryEventType,
  DeliveryEvent,
  TOPICS,
  OrderEvent,
  generateCorrelationId,
  lifecycleEventId,
  ConflictError,
  OrderPayload,
  PhoneNotVerifiedError,
  MAX_CART_ITEM_QUANTITY,
  OutOfDeliveryAreaError,
  RestaurantUnavailableError,
  haversineKm,
} from '@food-delivery/shared';
import { DeliveryAddress, OrdersRepository } from '../repositories/orders.repository';
import { OrderPaymentStatus, outcomeFor } from '../common/order-outcome';
import { itemsSubtotal, priceOrder } from '../common/pricing';
import { APP_CONFIG, AppConfig } from '../config/app-config';

export interface OrderQuote {
  subtotalAmount: string;
  deliveryFee: string;
  totalAmount: string;
  currency: 'EGP';
}

export interface OrderFeeSplit {
  orderId: string;
  deliveryFee: string;
  driverFeeShare: string;
  platformFeeShare: string;
  driverCancelFeeShare: string;
}
import { ORDER_LIST_FILTER_STATUSES, OrderListFilter } from '../dto/list-orders-query.dto';
import { CartServiceClient } from '../common/cart-service.client';
import { RestaurantServiceClient } from '../common/restaurant-service.client';
import { UserServiceClient } from '../common/user-service.client';
import { OutboxRelayService } from '../common/outbox-relay.service';
import { cancellationRefusal, isRoleAllowedForTransition } from '../common/order-transition-rules';
import { historyActorFor } from '../common/order-history-actor';
import { UpdateOrderStatusDto } from '../dto/update-order-status.dto';
import { CreateOrderDto } from '../dto/create-order.dto';
import { AdminListOrdersQueryDto } from '../dto/admin-list-orders-query.dto';
import { TimelineItem } from '../dto/admin-order-timeline.dto';
import { TimelineClients } from '../common/timeline-clients.client';
import { Order } from '../entities/order.entity';

/** The order event for each status an order can be moved to. */
const ORDER_STATUS_EVENTS: Partial<Record<OrderStatus, OrderEventType>> = {
  [OrderStatus.PAYMENT_PENDING]: OrderEventType.PAYMENT_PENDING,
  [OrderStatus.CONFIRMED]: OrderEventType.CONFIRMED,
  [OrderStatus.FAILED]: OrderEventType.FAILED,
  [OrderStatus.CANCELLED]: OrderEventType.CANCELLED,
  [OrderStatus.PREPARING]: OrderEventType.PREPARING,
  [OrderStatus.READY_FOR_PICKUP]: OrderEventType.READY_FOR_PICKUP,
  [OrderStatus.DRIVER_ASSIGNED]: OrderEventType.DRIVER_ASSIGNED,
  [OrderStatus.PICKED_UP]: OrderEventType.PICKED_UP,
  [OrderStatus.DELIVERED]: OrderEventType.DELIVERED,
};

/** The lifecycle event for an order as written; the eventId is stable per (order, event type). */
/**
 * The fee split is internal (#145): reads never select it, but an order just created still holds it
 * in memory, so strip it before the order goes back to the customer.
 */
export function withoutFeeSplit(order: Order): Order {
  const { driverFeeShare, platformFeeShare, driverCancelFeeShare, ...visible } = order;
  void driverFeeShare;
  void platformFeeShare;
  void driverCancelFeeShare;
  return visible as Order;
}

function orderEvent(order: Order, eventType: OrderEventType): OrderEvent {
  return {
    eventId: lifecycleEventId(order.id, eventType),
    eventType,
    timestamp: new Date().toISOString(),
    correlationId: generateCorrelationId(),
    payload: {
      orderId: order.id,
      customerId: order.customerId,
      restaurantId: order.restaurantId,
      total: parseFloat(order.totalAmount),
      status: order.status,
      ...(order.cancelledBy ? { cancelledBy: order.cancelledBy as OrderPayload['cancelledBy'] } : {}),
      ...(order.cancellationReason ? { cancellationReason: order.cancellationReason } : {}),
      ...(order.cancellationNote ? { cancellationNote: order.cancellationNote } : {}),
    },
  };
}

@Injectable()
export class OrdersService implements OnModuleInit {
  private readonly logger = new Logger(OrdersService.name);

  constructor(
    private readonly orders: OrdersRepository,
    private readonly cartClient: CartServiceClient,
    private readonly restaurantClient: RestaurantServiceClient,
    private readonly outbox: OutboxRelayService,
    private readonly kafkaConsumer: KafkaConsumerService,
    private readonly userClient: UserServiceClient,
    @Inject(APP_CONFIG) private readonly config: AppConfig,
    private readonly timeline: TimelineClients,
  ) {}

  async onModuleInit() {
    await this.kafkaConsumer.subscribe<PaymentEvent['payload']>(
      TOPICS.PAYMENT_EVENTS,
      PaymentEventType.CREATED,
      async (event) => {
        await this.orders.recordPaymentStatus(event.payload.orderId, OrderPaymentStatus.PENDING);
        await this.syncStatusFromEvent(event.payload.orderId, OrderStatus.PAYMENT_PENDING);
      },
    );

    await this.kafkaConsumer.subscribe<PaymentEvent['payload']>(
      TOPICS.PAYMENT_EVENTS,
      PaymentEventType.COMPLETED,
      async (event) => {
        await this.orders.recordPaymentStatus(event.payload.orderId, OrderPaymentStatus.COMPLETED);
        await this.syncStatusFromEvent(event.payload.orderId, OrderStatus.CONFIRMED);
      },
    );

    await this.kafkaConsumer.subscribe<PaymentEvent['payload']>(
      TOPICS.PAYMENT_EVENTS,
      PaymentEventType.FAILED,
      async (event) => {
        await this.orders.recordPaymentStatus(event.payload.orderId, OrderPaymentStatus.FAILED);
        // A declined payment is FAILED, not CANCELLED: payment-service syncs the same status over
        // HTTP, so both paths must agree or the second writer hits an invalid transition.
        await this.syncStatusFromEvent(event.payload.orderId, OrderStatus.FAILED);
      },
    );

    // #56: the payment was refunded (the order was cancelled after it was paid). Only the payment
    // line changes; the order is already CANCELLED.
    await this.kafkaConsumer.subscribe<PaymentEvent['payload']>(
      TOPICS.PAYMENT_EVENTS,
      PaymentEventType.REFUNDED,
      async (event) => {
        await this.orders.recordPaymentStatus(event.payload.orderId, OrderPaymentStatus.REFUNDED);
      },
    );

    await this.kafkaConsumer.subscribe<DeliveryEvent['payload']>(
      TOPICS.DELIVERY_EVENTS,
      DeliveryEventType.DRIVER_ASSIGNED,
      async (event) => {
        await this.syncStatusFromEvent(event.payload.orderId, OrderStatus.DRIVER_ASSIGNED);
      },
    );

    await this.kafkaConsumer.subscribe<DeliveryEvent['payload']>(
      TOPICS.DELIVERY_EVENTS,
      DeliveryEventType.PICKED_UP,
      async (event) => {
        await this.syncStatusFromEvent(event.payload.orderId, OrderStatus.PICKED_UP);
      },
    );

    await this.kafkaConsumer.subscribe<DeliveryEvent['payload']>(
      TOPICS.DELIVERY_EVENTS,
      DeliveryEventType.COMPLETED,
      async (event) => {
        await this.syncStatusFromEvent(event.payload.orderId, OrderStatus.DELIVERED);
      },
    );

    // #53: the platform cancelled the delivery (POST /deliveries/:id/cancel). delivery-service also
    // cancels the order over HTTP; whichever arrives first records the platform's reason, which the
    // event carries too.
    await this.kafkaConsumer.subscribe<DeliveryEvent['payload']>(
      TOPICS.DELIVERY_EVENTS,
      DeliveryEventType.CANCELLED,
      async (event) => {
        await this.syncStatusFromEvent(event.payload.orderId, OrderStatus.CANCELLED, event.payload.cancellationReason);
      },
    );

    await this.kafkaConsumer.start();
  }

  async createFromCart(
    customerId: string,
    authHeader: string,
    idempotencyKey?: string,
    checkout: CreateOrderDto = {},
  ): Promise<Order> {
    if (idempotencyKey) {
      const prior = await this.orders.findByCustomerAndIdempotencyKey(customerId, idempotencyKey);
      if (prior) {
        return prior;
      }
    }

    if (this.config.phoneVerificationRequired) {
      await this.assertVerifiedPhone(authHeader);
    }

    // #42: re-checked against the menu now (409 CartChanged with what changed, the cart already updated).
    const cart = await this.cartClient.getValidatedCart(authHeader);

    if (cart.items.length === 0 || !cart.restaurantId) {
      throw new BadRequestError('Cart is empty');
    }
    const oversized = cart.items.find((item) => !Number.isInteger(item.quantity) || item.quantity < 1 || item.quantity > MAX_CART_ITEM_QUANTITY);
    if (oversized) {
      throw new BadRequestError(`Each item's quantity must be between 1 and ${MAX_CART_ITEM_QUANTITY}`);
    }

    const restaurant = await this.restaurantClient.getRestaurant(cart.restaurantId);
    // #208, defense in depth: restaurant-service already answers 404 for a restaurant that isn't approved.
    // A missing field (an older restaurant-service during a rolling deploy) means approved.
    if (restaurant.approvalStatus !== undefined && restaurant.approvalStatus !== 'APPROVED') {
      throw new RestaurantUnavailableError(RestaurantStatus.CLOSED);
    }
    // #286: only OPEN restaurants take orders; BUSY says "try again shortly", CLOSED/SUSPENDED say closed.
    if (restaurant.status !== RestaurantStatus.OPEN) {
      throw new RestaurantUnavailableError(restaurant.status);
    }

    const delivery = await this.resolveDeliveryAddress(checkout, authHeader);
    if (
      restaurant.latitude !== null &&
      restaurant.latitude !== undefined &&
      restaurant.longitude !== null &&
      restaurant.longitude !== undefined &&
      delivery.latitude !== null &&
      delivery.longitude !== null
    ) {
      const distanceKm = haversineKm(
        restaurant.latitude,
        restaurant.longitude,
        delivery.latitude,
        delivery.longitude,
      );
      if (distanceKm > restaurant.deliveryRadiusKm) {
        throw new OutOfDeliveryAreaError(distanceKm, restaurant.deliveryRadiusKm);
      }
    }
    // Older clients and profile-only addresses have no coordinates; checkout remains compatible until they send them.
    const customerFirstName = await this.customerFirstName(authHeader);

    try {
      const order = await this.orders.create(
        customerId,
        cart.restaurantId,
        cart.items.map((item) => ({
          menuItemId: item.menuItemId,
          name: item.name,
          price: item.price,
          quantity: item.quantity,
        })),
        // Fee and split are priced here and stored with the order (#145), from the re-checked items (#42).
        priceOrder(itemsSubtotal(cart.items), this.config.pricing),
        idempotencyKey,
        delivery,
        (created) => orderEvent(created, OrderEventType.CREATED),
        customerFirstName,
      );
      this.outbox.kick();

      await this.cartClient.clearCart(authHeader);

      return withoutFeeSplit(order);
    } catch (error) {
      if (idempotencyKey) {
        const winner = await this.orders.findByCustomerAndIdempotencyKey(customerId, idempotencyKey);
        if (winner) {
          return winner;
        }
      }
      throw error;
    }
  }

  /** What checking out the current cart would cost (#145), priced by the same rules as the order. */
  async quote(authHeader: string): Promise<OrderQuote> {
    const cart = await this.cartClient.getCart(authHeader);
    const { subtotalAmount, deliveryFee, totalAmount } = priceOrder(cart.items.length ? cart.total : 0, this.config.pricing);
    return { subtotalAmount, deliveryFee, totalAmount, currency: 'EGP' };
  }

  /** The order's internal fee split, for delivery-service's earnings ledger (ADMIN-only route). */
  async getFeeSplit(id: string): Promise<OrderFeeSplit> {
    const split = await this.orders.findFeeSplit(id);
    if (!split) throw new NotFoundError(`Order ${id} not found`);
    return {
      orderId: split.id,
      deliveryFee: split.deliveryFee ?? '0.00',
      driverFeeShare: split.driverFeeShare ?? '0.00',
      platformFeeShare: split.platformFeeShare ?? '0.00',
      driverCancelFeeShare: split.driverCancelFeeShare ?? '0.00',
    };
  }

  async getById(id: string, requesterId: string, requesterRole: UserRole): Promise<Order> {
    const order = await this.findOrThrow(id);

    // SYSTEM: payment- and delivery-service reading the order they act on (#202).
    if (requesterRole === UserRole.ADMIN || requesterRole === UserRole.SYSTEM || order.customerId === requesterId) {
      return order;
    }

    if (requesterRole === UserRole.RESTAURANT_OWNER) {
      await this.restaurantClient.assertOwnership(order.restaurantId, requesterId);
      return order;
    }

    throw new ForbiddenError('You do not have access to this order');
  }

  /**
   * The drop-off address for a new order: the one sent at checkout, otherwise the customer's profile
   * address. It is copied onto the order, so later profile edits never move a placed order.
   * Coordinates are only taken together with an address sent at checkout.
   */
  private async resolveDeliveryAddress(checkout: CreateOrderDto, authHeader: string): Promise<DeliveryAddress> {
    const notes = checkout.deliveryNotes || null;
    if (checkout.deliveryAddress) {
      return {
        address: checkout.deliveryAddress,
        notes,
        latitude: checkout.deliveryLatitude ?? null,
        longitude: checkout.deliveryLongitude ?? null,
      };
    }
    if (checkout.deliveryLatitude !== undefined || checkout.deliveryLongitude !== undefined) {
      throw new BadRequestError('deliveryLatitude/deliveryLongitude require a deliveryAddress');
    }

    const profileAddress = (await this.userClient.getOwnProfile(authHeader)).address?.trim();
    if (!profileAddress) {
      throw new BadRequestError(
        'A delivery address is required: send deliveryAddress or add an address to your profile',
      );
    }
    return { address: profileAddress, notes, latitude: null, longitude: null };
  }

  /** Today's orders and item revenue for the owner's restaurant (#154). */
  async todaySummary(restaurantId: string, requesterId: string) {
    await this.restaurantClient.assertOwnership(restaurantId, requesterId);
    return { restaurantId, timezone: 'Africa/Cairo', currency: 'EGP', ...(await this.orders.todaySummary(restaurantId)) };
  }

  /** #153: ordering needs a verified phone when the gate is on; the app answers with the verification step. */
  private async assertVerifiedPhone(authHeader: string): Promise<void> {
    const profile = await this.userClient.getOwnProfile(authHeader);
    if (!profile.phoneVerifiedAt) {
      throw new PhoneNotVerifiedError('Verify your phone number to place orders.');
    }
  }

  /** The customer's first name for the kitchen (#154); best effort, checkout never fails over it. */
  private async customerFirstName(authHeader: string): Promise<string | null> {
    try {
      const fullName = (await this.userClient.getOwnProfile(authHeader)).fullName?.trim();
      return fullName ? fullName.split(/\s+/)[0].slice(0, 60) : null;
    } catch {
      return null;
    }
  }

  async listByCustomer(customerId: string, page: number, limit: number, filter?: OrderListFilter): Promise<PaginatedResult<Order>> {
    const statuses = filter ? ORDER_LIST_FILTER_STATUSES[filter] : null;
    const [items, total] = await this.orders.findByCustomer(customerId, page, limit, statuses);
    return { items, page, limit, total, totalPages: Math.ceil(total / limit) || 1 };
  }

  async listByRestaurant(
    restaurantId: string,
    requesterId: string,
    page: number,
    limit: number,
  ): Promise<PaginatedResult<Order>> {
    await this.restaurantClient.assertOwnership(restaurantId, requesterId);
    const [items, total] = await this.orders.findByRestaurant(restaurantId, page, limit);
    return { items, page, limit, total, totalPages: Math.ceil(total / limit) || 1 };
  }

  /** #212: staff list of every order; guarded by PermissionsGuard (`support.read`). */
  async listForAdmin(query: AdminListOrdersQueryDto): Promise<PaginatedResult<Order>> {
    const [items, total] = await this.orders.findForAdmin(query.page, query.limit, {
      statuses: query.statuses(),
      q: query.q,
      id: query.id,
      customerId: query.customerId,
      restaurantId: query.restaurantId,
      sort: query.sort === 'createdAt:asc' ? 'ASC' : 'DESC',
    });
    return { items, page: query.page, limit: query.limit, total, totalPages: Math.ceil(total / query.limit) || 1 };
  }

  /**
   * #217: the full staff view of one order (`support.read`): items and prices, the fee split, the
   * drop-off snapshot and the payment line. Customer, restaurant and driver names resolve in the
   * admin app from the people/restaurant directories; this view carries ids and order-owned data only.
   */
  async adminGetById(id: string): Promise<Record<string, unknown>> {
    const order = await this.orders.findById(id);
    if (!order) throw new NotFoundError(`Order ${id} not found`);
    const feeSplit = await this.orders.findFeeSplit(id);
    const { driverFeeShare, platformFeeShare, driverCancelFeeShare, ...visible } = order;
    void driverFeeShare;
    void platformFeeShare;
    void driverCancelFeeShare;
    return {
      ...visible,
      feeSplit: feeSplit
        ? {
            deliveryFee: feeSplit.deliveryFee ?? '0.00',
            driverFeeShare: feeSplit.driverFeeShare ?? '0.00',
            platformFeeShare: feeSplit.platformFeeShare ?? '0.00',
            driverCancelFeeShare: feeSplit.driverCancelFeeShare ?? '0.00',
          }
        : null,
    };
  }

  /**
   * #217: the Order 360 timeline — the order's own status history merged with the payment,
   * delivery and notification slices (internal SYSTEM routes, ADR 001), time-sorted. A slice a
   * service didn't answer for is `unavailable`, never made up; notes arrive with #219.
   */
  async adminTimeline(id: string): Promise<{ orderId: string; items: TimelineItem[]; unavailable: string[] }> {
    const order = await this.findOrThrow(id);
    const [history, payment, delivery, notifications] = await Promise.all([
      this.orders.findStatusHistory(order.id),
      this.timeline.payment(order.id),
      this.timeline.delivery(order.id),
      this.timeline.notifications(order.id),
    ]);

    const items: TimelineItem[] = history.map((h) => ({
      at: h.at.toISOString(),
      source: 'ORDER',
      type: h.from ? `status:${h.to}` : 'created',
      actor: { type: h.actorType, id: h.actorId },
      details: { from: h.from, to: h.to, ...(h.reason ? { reason: h.reason } : {}) },
    }));

    const unavailable: string[] = [];
    for (const [source, slice] of [
      ['PAYMENT', payment],
      ['DELIVERY', delivery],
      ['NOTIFICATION', notifications],
    ] as const) {
      if (slice === null) unavailable.push(source);
      else items.push(...slice);
    }

    items.sort((a, b) => a.at.localeCompare(b.at));
    return { orderId: order.id, items, unavailable };
  }


  async updateStatus(
    id: string,
    requesterId: string,
    requesterRole: UserRole,
    dto: UpdateOrderStatusDto,
  ): Promise<Order> {
    const order = await this.findOrThrow(id);

    if (!isRoleAllowedForTransition(dto.status, requesterRole)) {
      throw new ForbiddenError(`Role ${requesterRole} cannot set order status to ${dto.status}`);
    }

    if (requesterRole === UserRole.CUSTOMER && order.customerId !== requesterId) {
      throw new ForbiddenError('You do not own this order');
    }

    if (requesterRole === UserRole.RESTAURANT_OWNER) {
      await this.restaurantClient.assertOwnership(order.restaurantId, requesterId);
    }

    // The cancellation window per actor (#53, #154). Cancelling an already cancelled order is a no-op below.
    if (dto.status === OrderStatus.CANCELLED && order.status !== OrderStatus.CANCELLED) {
      const refusal = cancellationRefusal(order.status, requesterId, requesterRole);
      if (refusal) throw new ConflictError(refusal);
    }

    if (order.status === dto.status) {
      return order;
    }

    if (!isTransitionAllowed(ORDER_TRANSITIONS, order.status, dto.status)) {
      throw new InvalidStateTransitionError('Order', order.status, dto.status);
    }

    const eventType = ORDER_STATUS_EVENTS[dto.status] ?? OrderEventType.CREATED;

    // Compare-and-set so two writers racing to the same status (e.g. payment-service's HTTP sync and
    // the payment.completed consumer) cannot both "win"; only the winner stages the event, in the same
    // transaction as the change (transactional outbox, #98).
    // Who ended the order and why is written in the same compare-and-set as the status (#143).
    // #217: the winner also writes the history row with the same actor and reason.
    const outcome = outcomeFor(dto.status, requesterRole, dto.reason) ?? {};
    const actor = historyActorFor(requesterRole, requesterId);
    const updated = await this.orders.updateStatus(
      id,
      order.status,
      dto.status,
      (changed) => orderEvent(changed, eventType),
      outcome,
      { ...actor, reason: dto.reason?.trim() || null },
    );
    if (!updated) {
      const current = await this.findOrThrow(id);
      if (current.status === dto.status) {
        return current; // Lost the race to a writer with the same target: already applied, publish nothing.
      }
      throw new InvalidStateTransitionError('Order', current.status, dto.status);
    }
    this.outbox.kick();

    return updated as Order;
  }

  /**
   * Applies the order status implied by a payment or delivery event. payment-service and
   * delivery-service own these transitions and also sync them over HTTP, so the event is a
   * convergence path: it must tolerate arriving after the HTTP sync (same status → no-op), being
   * redelivered, or arriving after the order has moved on (e.g. a late driver_assigned once the
   * order is picked up, or the customer cancelled while payment was pending) without failing the
   * consumer and ending up in the dead-letter topic.
   */
  async syncStatusFromEvent(orderId: string, target: OrderStatus, reason?: string): Promise<void> {
    const order = await this.orders.findById(orderId);
    if (!order) {
      this.logger.warn(`Ignoring event for unknown order ${orderId}`);
      return;
    }
    if (order.status === target) return;
    if (!isTransitionAllowed(ORDER_TRANSITIONS, order.status, target)) {
      this.logger.warn(`Ignoring stale event: order ${orderId} is ${order.status}, not moving to ${target}`);
      return;
    }
    await this.updateStatus(orderId, 'system', UserRole.SYSTEM, { status: target, ...(reason ? { reason } : {}) });
  }

  private async findOrThrow(id: string): Promise<Order> {
    const order = await this.orders.findById(id);
    if (!order) {
      throw new NotFoundError(`Order ${id} not found`);
    }
    return order;
  }
}

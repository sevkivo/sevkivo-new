import { OrderHistoryActorType, OrderStatusHistory } from '../entities/order-status-history.entity';
import { historyActorFor } from '../common/order-history-actor';
import { UserRole } from '@food-delivery/shared';

describe('historyActorFor (#217)', () => {
  it('maps a CUSTOMER caller to themselves', () => {
    expect(historyActorFor(UserRole.CUSTOMER, 'u1')).toEqual({ actorType: OrderHistoryActorType.CUSTOMER, actorId: 'u1' });
  });

  it('maps a RESTAURANT_OWNER caller to RESTAURANT', () => {
    expect(historyActorFor(UserRole.RESTAURANT_OWNER, 'u2')).toEqual({ actorType: OrderHistoryActorType.RESTAURANT, actorId: 'u2' });
  });

  it('maps a DRIVER caller to DRIVER', () => {
    expect(historyActorFor(UserRole.DRIVER, 'u3')).toEqual({ actorType: OrderHistoryActorType.DRIVER, actorId: 'u3' });
  });

  it('maps an ADMIN caller to STAFF, keeping the person behind it', () => {
    expect(historyActorFor(UserRole.ADMIN, 'staff-1')).toEqual({ actorType: OrderHistoryActorType.STAFF, actorId: 'staff-1' });
  });

  it('maps SYSTEM to SYSTEM with no person: sub is a service identity, not a user', () => {
    expect(historyActorFor(UserRole.SYSTEM, 'system:payment-service')).toEqual({
      actorType: OrderHistoryActorType.SYSTEM,
      actorId: null,
    });
  });
});

describe('OrderStatusHistory entity (#217)', () => {
  it('records a transition with its actor and reason', () => {
    const row = new OrderStatusHistory();
    row.orderId = 'order-1';
    row.from = 'CONFIRMED' as OrderStatusHistory['from'];
    row.to = 'CANCELLED' as OrderStatusHistory['to'];
    row.actorType = OrderHistoryActorType.RESTAURANT;
    row.actorId = 'owner-1';
    row.reason = 'Kitchen closed early';

    expect(row.from).toBe('CONFIRMED');
    expect(row.to).toBe('CANCELLED');
    expect(row.actorType).toBe('RESTAURANT');
    expect(row.reason).toBe('Kitchen closed early');
  });

  it('allows a null from (the creation row) and a null reason', () => {
    const row = new OrderStatusHistory();
    row.orderId = 'order-1';
    row.from = null;
    row.to = 'CREATED' as OrderStatusHistory['to'];
    row.actorType = OrderHistoryActorType.CUSTOMER;
    row.actorId = 'customer-1';
    row.reason = null;

    expect(row.from).toBeNull();
    expect(row.reason).toBeNull();
  });
});

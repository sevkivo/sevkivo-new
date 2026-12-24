import { UserRole } from '@food-delivery/shared';
import { OrderHistoryActorType } from '../entities/order-status-history.entity';

/**
 * The history actor for a transition (#217), from the JWT role of whoever moved the order. ADMIN-role
 * callers are the platform's staff (support, ops); SYSTEM covers the service-driven paths (payment
 * sync, delivery events, auto-dispatch). The actorId is the caller's user id when there was one —
 * customers and staff — and null for SYSTEM, where `sub` is a service identity, not a person.
 */
export function historyActorFor(role: UserRole, requesterId: string): { actorType: OrderHistoryActorType; actorId: string | null } {
  switch (role) {
    case UserRole.CUSTOMER:
      return { actorType: OrderHistoryActorType.CUSTOMER, actorId: requesterId };
    case UserRole.RESTAURANT_OWNER:
      return { actorType: OrderHistoryActorType.RESTAURANT, actorId: requesterId };
    case UserRole.DRIVER:
      return { actorType: OrderHistoryActorType.DRIVER, actorId: requesterId };
    case UserRole.ADMIN:
      return { actorType: OrderHistoryActorType.STAFF, actorId: requesterId };
    default:
      return { actorType: OrderHistoryActorType.SYSTEM, actorId: null };
  }
}

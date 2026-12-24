import { Controller, ForbiddenException, Get, Param, ParseUUIDPipe, Req, UseGuards } from '@nestjs/common';
import { ApiExcludeController } from '@nestjs/swagger';
import { JwtAuthGuard, Roles, RolesGuard, UserRole } from '@food-delivery/shared';
import { DeliveriesRepository } from '../repositories/deliveries.repository';

/**
 * Internal only (`/internal/...` is never reached through the gateway). order-service's staff
 * Order 360 timeline (#217) reads the delivery's assignment, pickup, completion and cancellation
 * with the driver. SYSTEM tokens only; the caller is checked by name, like every internal route.
 */
@ApiExcludeController()
@Controller('internal/deliveries')
export class InternalDeliveriesController {
  constructor(private readonly deliveries: DeliveriesRepository) {}

  @Get('orders/:orderId/timeline')
  @UseGuards(JwtAuthGuard, RolesGuard)
  @Roles(UserRole.SYSTEM)
  async timeline(
    @Param('orderId', new ParseUUIDPipe()) orderId: string,
    @Req() request: { user?: { sub?: string } },
  ): Promise<{ items: Array<{ at: string; source: 'DELIVERY'; type: string; actor: { type: string; id: string | null } | null; details: Record<string, unknown> }> }> {
    if (request.user?.sub !== 'system:order-service') throw new ForbiddenException('Only order-service reads this');

    const delivery = await this.deliveries.findByOrderId(orderId);
    if (!delivery) return { items: [] };

    const items: Array<{ at: string; source: 'DELIVERY'; type: string; actor: { type: string; id: string | null } | null; details: Record<string, unknown> }> = [
      { at: delivery.createdAt.toISOString(), source: 'DELIVERY', type: 'delivery:CREATED', actor: { type: 'SYSTEM', id: null }, details: { deliveryId: delivery.id } },
    ];
    if (delivery.assignedAt) {
      items.push({ at: delivery.assignedAt.toISOString(), source: 'DELIVERY', type: 'delivery:DRIVER_ASSIGNED', actor: null, details: { deliveryId: delivery.id, driverId: delivery.driverId ?? null } });
    }
    if (delivery.pickedUpAt) {
      items.push({ at: delivery.pickedUpAt.toISOString(), source: 'DELIVERY', type: 'delivery:PICKED_UP', actor: delivery.driverId ? { type: 'DRIVER', id: delivery.driverId } : null, details: { deliveryId: delivery.id } });
    }
    if (delivery.deliveredAt) {
      items.push({ at: delivery.deliveredAt.toISOString(), source: 'DELIVERY', type: 'delivery:COMPLETED', actor: delivery.driverId ? { type: 'DRIVER', id: delivery.driverId } : null, details: { deliveryId: delivery.id } });
    }
    if (delivery.cancelledAt) {
      items.push({ at: delivery.cancelledAt.toISOString(), source: 'DELIVERY', type: 'delivery:CANCELLED', actor: { type: 'SYSTEM', id: null }, details: { deliveryId: delivery.id, ...(delivery.cancellationReason ? { reason: delivery.cancellationReason } : {}) } });
    }

    items.sort((a, b) => a.at.localeCompare(b.at));
    return { items };
  }
}

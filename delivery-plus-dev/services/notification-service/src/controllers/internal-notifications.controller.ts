import { Controller, ForbiddenException, Get, Param, ParseUUIDPipe, Req, UseGuards } from '@nestjs/common';
import { ApiExcludeController } from '@nestjs/swagger';
import { JwtAuthGuard, Roles, RolesGuard, UserRole } from '@food-delivery/shared';
import { NotificationsRepository } from '../repositories/notifications.repository';

/**
 * Internal only (`/internal/...` is never reached through the gateway). order-service's staff
 * Order 360 timeline (#217) reads the notifications the order's stages sent. SYSTEM tokens only;
 * the caller is checked by name, like every internal route. No message bodies here — only types
 * and times, so the timeline never carries customer-facing text into staff views.
 */
@ApiExcludeController()
@Controller('internal/notifications')
export class InternalNotificationsController {
  constructor(private readonly notifications: NotificationsRepository) {}

  @Get('orders/:orderId/timeline')
  @UseGuards(JwtAuthGuard, RolesGuard)
  @Roles(UserRole.SYSTEM)
  async timeline(
    @Param('orderId', new ParseUUIDPipe()) orderId: string,
    @Req() request: { user?: { sub?: string } },
  ): Promise<{ items: Array<{ at: string; source: 'NOTIFICATION'; type: string; actor: null; details: Record<string, unknown> }> }> {
    if (request.user?.sub !== 'system:order-service') throw new ForbiddenException('Only order-service reads this');

    const { items } = await this.notifications.findByOrder(orderId);
    return {
      items: items.map((notification) => ({
        at: notification.createdAt.toISOString(),
        source: 'NOTIFICATION' as const,
        type: `notification:${notification.type}`,
        actor: null,
        details: { notificationId: notification.id },
      })),
    };
  }
}

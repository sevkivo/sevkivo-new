import { Controller, ForbiddenException, Get, Param, ParseUUIDPipe, Req, UseGuards } from '@nestjs/common';
import { ApiExcludeController } from '@nestjs/swagger';
import { JwtAuthGuard, Roles, RolesGuard, UserRole } from '@food-delivery/shared';
import { PaymentsRepository } from '../repositories/payments.repository';

/**
 * Internal only (`/internal/...` is never reached through the gateway). order-service's staff
 * Order 360 timeline (#217) reads the payment attempts, outcome and refund of an order.
 * SYSTEM tokens only; the caller is checked by name, like every internal route.
 */
@ApiExcludeController()
@Controller('internal/payments')
export class InternalPaymentsController {
  constructor(private readonly payments: PaymentsRepository) {}

  @Get('orders/:orderId/timeline')
  @UseGuards(JwtAuthGuard, RolesGuard)
  @Roles(UserRole.SYSTEM)
  async timeline(
    @Param('orderId', new ParseUUIDPipe()) orderId: string,
    @Req() request: { user?: { sub?: string } },
  ): Promise<{ items: Array<{ at: string; source: 'PAYMENT'; type: string; actor: { type: string; id: string | null } | null; details: Record<string, unknown> }> }> {
    if (request.user?.sub !== 'system:order-service') throw new ForbiddenException('Only order-service reads this');

    const [payments, refunds] = await Promise.all([
      this.payments.findByOrder(orderId),
      this.payments.refundsByOrder(orderId),
    ]);

    type TimelineRow = { at: string; source: 'PAYMENT'; type: string; actor: { type: string; id: string | null } | null; details: Record<string, unknown> };
    const items: TimelineRow[] = payments.map((payment) => ({
      at: payment.createdAt.toISOString(),
      source: 'PAYMENT' as const,
      type: `payment:${payment.status}`,
      actor: { type: 'SYSTEM', id: null },
      details: {
        paymentId: payment.id,
        amount: payment.amount,
        ...(payment.failureReason ? { failureReason: payment.failureReason } : {}),
      },
    }));

    for (const refund of refunds) {
      items.push({
        at: refund.createdAt.toISOString(),
        source: 'PAYMENT',
        type: 'refund',
        actor: refund.requestedBy ? { type: 'STAFF', id: refund.requestedBy } : { type: 'SYSTEM', id: null },
        details: { refundId: refund.id, amount: refund.amount, reason: refund.reason, initiatedBy: refund.initiatedBy, provider: refund.provider },
      });
    }

    items.sort((a, b) => a.at.localeCompare(b.at));
    return { items };
  }
}

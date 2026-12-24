import { Controller, Get, Param, ParseUUIDPipe, Query, UseGuards } from '@nestjs/common';
import { ApiBearerAuth, ApiOperation, ApiTags } from '@nestjs/swagger';
import { JwtAuthGuard, PermissionsGuard, RateLimitGuard, RequirePermissions } from '@food-delivery/shared';
import { OrdersService } from '../services/orders.service';
import { AdminListOrdersQueryDto } from '../dto/admin-list-orders-query.dto';

/**
 * #212: staff admin routes. Each service owns its own `/admin` route space; the
 * gateway publishes it as `/api/admin/orders`. Staff JWT (role ADMIN) with the
 * `perms` claim required; SYSTEM tokens answer 401 (PermissionsGuard).
 * #217 adds the single-order staff view and the Order 360 timeline.
 */
@ApiTags('admin')
@ApiBearerAuth()
@UseGuards(JwtAuthGuard, PermissionsGuard, RateLimitGuard)
@Controller('admin/orders')
export class AdminOrdersController {
  constructor(private readonly ordersService: OrdersService) {}

  @Get()
  @RequirePermissions('support.read')
  @ApiOperation({
    summary: 'List all orders (staff with support.read)',
    description:
      'Page pagination: page + limit (max 100), explicit filters (id, customerId, restaurantId, status group) and q, which matches a full order id only. sort is createdAt:asc | createdAt:desc.',
  })
  list(@Query() query: AdminListOrdersQueryDto) {
    return this.ordersService.listForAdmin(query);
  }

  @Get(':id/timeline')
  @RequirePermissions('support.read')
  @ApiOperation({
    summary: "An order's Order 360 timeline (staff with support.read, #217)",
    description:
      'One merged, time-sorted list: the order status history, plus the payment, delivery and notification slices over internal SYSTEM routes (ADR 001). A source that did not answer is listed in `unavailable`, never made up. Internal notes arrive with #219.',
  })
  timeline(@Param('id', new ParseUUIDPipe()) id: string) {
    return this.ordersService.adminTimeline(id);
  }

  @Get(':id')
  @RequirePermissions('support.read')
  @ApiOperation({
    summary: 'The full staff view of one order (staff with support.read, #217)',
    description:
      "Items and prices, the internal fee split, the drop-off snapshot and the payment line. Names resolve in the admin app from the people and restaurant directories; this view carries ids and order-owned data only.",
  })
  detail(@Param('id', new ParseUUIDPipe()) id: string) {
    return this.ordersService.adminGetById(id);
  }
}

import { Inject, Injectable, Logger } from '@nestjs/common';
import { assertValidUuidV4 } from '@food-delivery/shared';
import { APP_CONFIG, AppConfig } from '../config/app-config';
import { SystemTokenService } from './system-token.service';
import { TimelineItem } from '../dto/admin-order-timeline.dto';

const LOOKUP_TIMEOUT_MS = 3000;

/**
 * The other services' parts of the Order 360 timeline (#217), with SYSTEM tokens over internal
 * routes (ADR 001). When a service doesn't answer, its slice is null — shown as unavailable,
 * never made up. The routes the services gain in this PR:
 * - payment-service   GET /internal/payments/orders/:orderId/timeline
 * - delivery-service  GET /internal/deliveries/orders/:orderId/timeline
 * - notification-service GET /internal/notifications/orders/:orderId/timeline
 */
@Injectable()
export class TimelineClients {
  private readonly logger = new Logger(TimelineClients.name);

  constructor(
    @Inject(APP_CONFIG) private readonly config: AppConfig,
    private readonly systemToken: SystemTokenService,
  ) {}

  payment(orderId: string): Promise<TimelineItem[] | null> {
    return this.call(orderId, `${this.config.paymentServiceUrl}/internal/payments/orders/${orderId}/timeline`);
  }

  delivery(orderId: string): Promise<TimelineItem[] | null> {
    return this.call(orderId, `${this.config.deliveryServiceUrl}/internal/deliveries/orders/${orderId}/timeline`);
  }

  notifications(orderId: string): Promise<TimelineItem[] | null> {
    return this.call(orderId, `${this.config.notificationServiceUrl}/internal/notifications/orders/${orderId}/timeline`);
  }

  private async call(orderId: string, url: string): Promise<TimelineItem[] | null> {
    // The id is validated before interpolation (uuid-checked), per the internal client contract.
    assertValidUuidV4(orderId, 'orderId');
    try {
      const response = await fetch(url, {
        headers: { Authorization: await this.systemToken.mint() },
        signal: AbortSignal.timeout(LOOKUP_TIMEOUT_MS),
      });
      if (response.status === 404) return [];
      if (!response.ok) {
        this.logger.warn(`timeline.lookup_failed status=${response.status} path=${new URL(url).pathname}`);
        return null;
      }
      const body = (await response.json()) as { items: TimelineItem[] };
      return body.items ?? [];
    } catch (error) {
      this.logger.warn(`timeline.lookup_failed ${error instanceof Error ? error.name : 'error'} path=${new URL(url).pathname}`);
      return null;
    }
  }
}

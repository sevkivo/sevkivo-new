import { phoneVerificationRequired, loadSystemJwtSecret } from '@food-delivery/shared';
import { PricingPolicy, pricingFromEnv } from '../common/pricing';

export const APP_CONFIG = Symbol('APP_CONFIG');

export interface AppConfig {
  serviceName: string;
  port: number;
  nodeEnv: string;
  databaseUrl: string;
  jwtSecret: string;
  /** #202: signs/verifies service-to-service SYSTEM tokens; required in production (see loadSystemJwtSecret). */
  systemJwtSecret: string;
  cartServiceUrl: string;
  restaurantServiceUrl: string;
  userServiceUrl: string;
  /** #217: the Order 360 timeline reads payment, delivery and notification state. */
  paymentServiceUrl: string;
  deliveryServiceUrl: string;
  notificationServiceUrl: string;
  /** #153: placing an order needs a verified phone (off by default). */
  phoneVerificationRequired: boolean;
  internalAuthService: string;
  internalAuthSecret: string;
  /** Delivery fee and its split (#145); see common/pricing.ts. */
  pricing: PricingPolicy;
}

export function loadConfig(): AppConfig {
  const required = ['DATABASE_URL', 'JWT_SECRET'];
  const missing = required.filter((key) => !process.env[key]);
  if (missing.length > 0) {
    throw new Error(`Missing required environment variables: ${missing.join(', ')}`);
  }

  return {
    serviceName: process.env.SERVICE_NAME || 'order-service',
    port: parseInt(process.env.PORT || '3006', 10),
    nodeEnv: process.env.NODE_ENV || 'development',
    databaseUrl: process.env.DATABASE_URL as string,
    jwtSecret: process.env.JWT_SECRET as string,
    systemJwtSecret: loadSystemJwtSecret(process.env.NODE_ENV || 'development'),
    cartServiceUrl: process.env.CART_SERVICE_URL || 'http://localhost:3005',
    restaurantServiceUrl: process.env.RESTAURANT_SERVICE_URL || 'http://localhost:3003',
    userServiceUrl: process.env.USER_SERVICE_URL || 'http://localhost:3002',
    paymentServiceUrl: process.env.PAYMENT_SERVICE_URL || 'http://localhost:3007',
    deliveryServiceUrl: process.env.DELIVERY_SERVICE_URL || 'http://localhost:3008',
    notificationServiceUrl: process.env.NOTIFICATION_SERVICE_URL || 'http://localhost:3011',
    phoneVerificationRequired: phoneVerificationRequired(),
    internalAuthService: process.env.INTERNAL_AUTH_SERVICE || 'order-service',
    internalAuthSecret: requireInternalAuthSecret(),
    pricing: pricingFromEnv(process.env),
  };
}

function requireInternalAuthSecret(): string {
  const secret = process.env.INTERNAL_AUTH_SECRET;
  if (!secret && process.env.NODE_ENV === 'production') {
    throw new Error('Missing required environment variables: INTERNAL_AUTH_SECRET');
  }
  return secret || 'local-internal-auth-development-only';
}

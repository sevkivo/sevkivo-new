import { GUARDS_METADATA, ROUTE_ARGS_METADATA } from '@nestjs/common/constants';
import { JwtAuthGuard, JwtPayload, ROLES_KEY, RolesGuard, UserRole } from '@food-delivery/shared';
import type { Response } from 'express';
import { DeliveriesController } from './deliveries.controller';
import { DeliveriesService } from '../services/deliveries.service';
import { DriverCardService } from '../services/driver-card.service';
import { DriverHistoryService } from '../services/driver-history.service';
import { RatingsService } from '../services/ratings.service';
import { EarningsService } from '../services/earnings.service';
import { DeliveryContactService } from '../services/delivery-contact.service';

const contacts = { forCustomer: jest.fn().mockResolvedValue(null), forDriver: jest.fn() };

describe('DeliveriesController', () => {
  it('requires a valid JWT on every route, including the read routes (401 otherwise)', () => {
    expect(Reflect.getMetadata(GUARDS_METADATA, DeliveriesController)).toContain(JwtAuthGuard);
  });

  it('passes the requester and their token through so ownership can be checked', async () => {
    const service = { getById: jest.fn(), getByOrderId: jest.fn().mockResolvedValue({ id: 'delivery-1' }) };
    const controller = new DeliveriesController(service as any, { getCard: jest.fn() } as unknown as DriverCardService, {} as DriverHistoryService, {} as RatingsService, {} as EarningsService, contacts as unknown as DeliveryContactService);
    const user = { sub: 'customer-1', email: 'c@example.com', role: 'CUSTOMER' } as any;

    await controller.getById('delivery-1', user, 'Bearer t');
    await controller.getByOrderId('order-1', user, 'Bearer t');

    const reader = { userId: 'customer-1', role: 'CUSTOMER', authHeader: 'Bearer t' };
    expect(service.getById).toHaveBeenCalledWith('delivery-1', reader);
    expect(service.getByOrderId).toHaveBeenCalledWith('order-1', reader);
  });

  it("adds the driver's phone for the order's customer only (#211)", async () => {
    const delivery = { id: 'delivery-1', status: 'IN_TRANSIT', driverId: 'driver-1' };
    const service = { getByOrderId: jest.fn().mockResolvedValue(delivery) };
    const phones = { forCustomer: jest.fn().mockResolvedValue('+201000000003') };
    const controller = new DeliveriesController(
      service as any,
      { getCard: jest.fn().mockResolvedValue(null) } as unknown as DriverCardService,
      {} as DriverHistoryService,
      {} as RatingsService,
      {} as EarningsService,
      phones as unknown as DeliveryContactService,
    );

    const customer = await controller.getByOrderId('order-1', { sub: 'customer-1', role: UserRole.CUSTOMER } as JwtPayload, 'Bearer t');
    expect(customer).toMatchObject({ driverPhone: '+201000000003' });
    expect(phones.forCustomer).toHaveBeenCalledWith(delivery, 'customer-1');

    for (const role of [UserRole.RESTAURANT_OWNER, UserRole.ADMIN, UserRole.DRIVER]) {
      const other = await controller.getByOrderId('order-1', { sub: 'someone', role } as JwtPayload, 'Bearer t');
      expect(other).toMatchObject({ driverPhone: null });
    }
    expect(phones.forCustomer).toHaveBeenCalledTimes(1);
  });

  describe('UUID validation on path params (#343)', () => {
    // Nest stores route-argument metadata on the controller class, keyed by method name.
    const argsOf = (name: string): Record<string, any> =>
      Reflect.getMetadata(ROUTE_ARGS_METADATA, DeliveriesController, name) ?? {};
    const routeMethods = Object.getOwnPropertyNames(DeliveriesController.prototype).filter(
      (name) => name !== 'constructor' && Object.keys(argsOf(name)).length > 0,
    );
    const idParams = routeMethods.flatMap((name) =>
      Object.values(argsOf(name))
        .filter((entry: any) => entry?.data === 'id' || entry?.data === 'orderId')
        .map((entry: any) => ({ method: name, data: entry.data, pipes: entry.pipes ?? [] })),
    );

    it('every id/orderId path param in the controller is validated by ParseUUIDPipe', () => {
      const unguarded = idParams.filter((p) => !p.pipes.some((pipe: any) => pipe.constructor.name === 'ParseUUIDPipe'));
      expect(unguarded).toEqual([]);
    });

    it('covers all nine patched params (8 id + 1 orderId)', () => {
      expect(idParams.filter((p) => p.data === 'id').length).toBe(8);
      expect(idParams.filter((p) => p.data === 'orderId').length).toBe(1);
    });
  });

  describe('GET me/current', () => {
    const handler = DeliveriesController.prototype.getMyCurrent;

    it('is for DRIVER accounts only (customers, owners and admins get 403)', () => {
      expect(Reflect.getMetadata(GUARDS_METADATA, handler)).toEqual([RolesGuard]);
      expect(Reflect.getMetadata(ROLES_KEY, handler)).toEqual([UserRole.DRIVER]);
    });

    it("resolves the driver from the caller's own token only", async () => {
      const current = { id: 'delivery-1' };
      const service = { getCurrentForDriver: jest.fn().mockResolvedValue(current) };
      const res = { status: jest.fn() };

      await expect(new DeliveriesController(service as unknown as DeliveriesService, {} as DriverCardService, {} as DriverHistoryService, {} as RatingsService, {} as EarningsService, contacts as unknown as DeliveryContactService).getMyCurrent('Bearer driver', res as unknown as Response)).resolves.toBe(current);
      expect(service.getCurrentForDriver).toHaveBeenCalledWith('Bearer driver');
      expect(res.status).not.toHaveBeenCalled();
    });

    it('answers 204 No Content when there is no active delivery', async () => {
      const service = { getCurrentForDriver: jest.fn().mockResolvedValue(null) };
      const res = { status: jest.fn() };

      await expect(new DeliveriesController(service as unknown as DeliveriesService, {} as DriverCardService, {} as DriverHistoryService, {} as RatingsService, {} as EarningsService, contacts as unknown as DeliveryContactService).getMyCurrent('Bearer driver', res as unknown as Response)).resolves.toBeUndefined();
      expect(res.status).toHaveBeenCalledWith(204);
    });
  });

  describe('GET by-order/:orderId driver card (#140)', () => {
    const user = { sub: 'customer-1', email: 'c@example.com', role: UserRole.CUSTOMER } as JwtPayload;
    const card = { displayName: 'Omar', avatarUrl: null, vehicleType: 'Scooter', licensePlate: 'ABC 123' };

    it('adds the card for an assigned delivery the reader is allowed to see', async () => {
      const service = { getByOrderId: jest.fn().mockResolvedValue({ id: 'delivery-1', driverId: 'driver-1', status: 'DRIVER_ASSIGNED' }) };
      const cards = { getCard: jest.fn().mockResolvedValue(card) };
      const result = await new DeliveriesController(service as unknown as DeliveriesService, cards as unknown as DriverCardService, {} as DriverHistoryService, {} as RatingsService, {} as EarningsService, contacts as unknown as DeliveryContactService).getByOrderId('order-1', user, 'Bearer t');

      expect(result).toMatchObject({ id: 'delivery-1', driverId: 'driver-1', driver: card });
      expect(cards.getCard).toHaveBeenCalledWith('driver-1');
    });

    it('no driver yet: driver is null and no lookup happens', async () => {
      const service = { getByOrderId: jest.fn().mockResolvedValue({ id: 'delivery-1', status: 'CREATED' }) };
      const cards = { getCard: jest.fn() };
      const result = await new DeliveriesController(service as unknown as DeliveriesService, cards as unknown as DriverCardService, {} as DriverHistoryService, {} as RatingsService, {} as EarningsService, contacts as unknown as DeliveryContactService).getByOrderId('order-1', user, 'Bearer t');

      expect(result).toMatchObject({ driver: null });
      expect(cards.getCard).not.toHaveBeenCalled();
    });

    it('another customer: authorization fails first, so no card is ever composed', async () => {
      const service = { getByOrderId: jest.fn().mockRejectedValue(new Error('You do not have access to this order')) };
      const cards = { getCard: jest.fn() };
      await expect(new DeliveriesController(service as unknown as DeliveriesService, cards as unknown as DriverCardService, {} as DriverHistoryService, {} as RatingsService, {} as EarningsService, contacts as unknown as DeliveryContactService).getByOrderId('order-1', user, 'Bearer other')).rejects.toThrow('access');
      expect(cards.getCard).not.toHaveBeenCalled();
    });
  });

  describe('getMyHistory (#142)', () => {
    it('is for DRIVER accounts only (customers, owners and admins get 403)', () => {
      const handler = DeliveriesController.prototype.getMyHistory;
      expect(Reflect.getMetadata(GUARDS_METADATA, handler)).toEqual([RolesGuard]);
      expect(Reflect.getMetadata(ROLES_KEY, handler)).toEqual([UserRole.DRIVER]);
    });

    it('passes the caller token and the validated query to the history service', async () => {
      const page = { items: [], page: 2, limit: 5, total: 0, totalPages: 1 };
      const history = { getForDriver: jest.fn().mockResolvedValue(page) };
      const controller = new DeliveriesController({} as DeliveriesService, {} as DriverCardService, history as unknown as DriverHistoryService, {} as RatingsService, {} as EarningsService, contacts as unknown as DeliveryContactService);

      await expect(controller.getMyHistory('Bearer driver', { status: 'completed', page: 2, limit: 5 })).resolves.toBe(page);
      expect(history.getForDriver).toHaveBeenCalledWith('Bearer driver', { status: 'completed', page: 2, limit: 5 });
    });
  });

  describe('ratings (#144)', () => {
    const roles = (handler: object) => [Reflect.getMetadata(GUARDS_METADATA, handler), Reflect.getMetadata(ROLES_KEY, handler)];

    it('lets only customers rate, customers and admins read, and drivers read their own summary', () => {
      expect(roles(DeliveriesController.prototype.rate)).toEqual([[RolesGuard], [UserRole.CUSTOMER]]);
      expect(roles(DeliveriesController.prototype.getRating)).toEqual([[RolesGuard], [UserRole.CUSTOMER, UserRole.ADMIN]]);
      expect(roles(DeliveriesController.prototype.getMyRatingSummary)).toEqual([[RolesGuard], [UserRole.DRIVER]]);
    });

    it('answers 201 for a new rating and 200 for an identical retry', async () => {
      const rating = { score: 5, comment: null, createdAt: new Date() };
      const ratings = { rate: jest.fn().mockResolvedValueOnce({ rating, created: true }).mockResolvedValueOnce({ rating, created: false }) };
      const controller = new DeliveriesController({} as DeliveriesService, {} as DriverCardService, {} as DriverHistoryService, ratings as unknown as RatingsService, {} as EarningsService, contacts as unknown as DeliveryContactService);
      const user = { sub: 'customer-1', role: UserRole.CUSTOMER } as JwtPayload;
      const res = { status: jest.fn() };

      await expect(controller.rate('delivery-1', user, { score: 5 }, res as unknown as Response)).resolves.toBe(rating);
      expect(res.status).toHaveBeenLastCalledWith(201);
      await controller.rate('delivery-1', user, { score: 5 }, res as unknown as Response);
      expect(res.status).toHaveBeenLastCalledWith(200);
      expect(ratings.rate).toHaveBeenCalledWith('delivery-1', { userId: 'customer-1', role: UserRole.CUSTOMER }, { score: 5 });
    });
  });
});

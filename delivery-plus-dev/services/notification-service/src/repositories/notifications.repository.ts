import { Injectable } from '@nestjs/common';
import { InjectRepository } from '@nestjs/typeorm';
import { Repository } from 'typeorm';
import { Notification, NotificationType, NotificationParams } from '../entities/notification.entity';

@Injectable()
export class NotificationsRepository {
  constructor(
    @InjectRepository(Notification)
    private readonly repo: Repository<Notification>,
  ) {}

  async create(
    userId: string,
    type: NotificationType,
    title: string,
    message: string,
    localized: { messageKey?: string | null; params?: NotificationParams | null } = {},
  ): Promise<Notification> {
    const notification = this.repo.create({ userId, type, title, message, messageKey: localized.messageKey ?? null, params: localized.params ?? null });
    return this.repo.save(notification);
  }

  async findByUserId(userId: string, limit = 50, offset = 0): Promise<[Notification[], number]> {
    return this.repo.findAndCount({
      where: { userId },
      order: { createdAt: 'DESC' },
      take: limit,
      skip: offset,
    });
  }

  /** #217: the order's notifications, oldest first (params.orderId, written with each stage). */
  async findByOrder(orderId: string, limit = 100): Promise<{ items: Notification[] }> {
    const items = await this.repo
      .createQueryBuilder('n')
      .where("n.params ->> 'orderId' = :orderId", { orderId })
      .orderBy('n.createdAt', 'ASC')
      .take(limit)
      .getMany();
    return { items };
  }

  /** Marks the notification read only if it belongs to `userId`; returns whether it did. */
  async markAsReadForUser(id: string, userId: string): Promise<boolean> {
    const result = await this.repo.update({ id, userId }, { isRead: true });
    return (result.affected ?? 0) > 0;
  }

  async markAllAsRead(userId: string): Promise<void> {
    await this.repo.update({ userId, isRead: false }, { isRead: true });
  }
}

import { Column, CreateDateColumn, Entity, Index, PrimaryGeneratedColumn } from 'typeorm';
import { OrderStatus } from '@food-delivery/shared';

/** Who made a status change (#217): the platform's actors, mapped from the JWT role or the event source. */
export enum OrderHistoryActorType {
  CUSTOMER = 'CUSTOMER',
  RESTAURANT = 'RESTAURANT',
  DRIVER = 'DRIVER',
  SYSTEM = 'SYSTEM',
  STAFF = 'STAFF',
}

/**
 * One append-only row per order status transition (#217). Written in the same transaction as the
 * compare-and-set that moved the order, so a row exists exactly when the transition won. Never
 * updated or deleted; `from` is null for the order's creation row.
 *
 * `orderId` is a plain column with the FK in the migration (no relation object): the history is
 * never loaded through an Order, and a relation would map a second `orderId` column.
 */
@Entity('order_status_history')
@Index('IDX_order_status_history_order_at', ['orderId', 'at'])
export class OrderStatusHistory {
  @PrimaryGeneratedColumn('uuid')
  id!: string;

  @Column({ type: 'uuid' })
  orderId!: string;

  /** The status before the change; null only for the order's creation row. */
  @Column({ type: 'enum', enum: OrderStatus, nullable: true })
  from!: OrderStatus | null;

  @Column({ type: 'enum', enum: OrderStatus })
  to!: OrderStatus;

  @Column({ type: 'enum', enum: OrderHistoryActorType })
  actorType!: OrderHistoryActorType;

  /** The user behind the change when there was one; null for SYSTEM. */
  @Column({ type: 'uuid', nullable: true })
  actorId!: string | null;

  /** The transition's reason when one was given (cancellations, staff actions); never derived later. */
  @Column({ type: 'varchar', length: 300, nullable: true })
  reason!: string | null;

  @CreateDateColumn()
  at!: Date;
}

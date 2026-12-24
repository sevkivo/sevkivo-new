import { MigrationInterface, QueryRunner } from 'typeorm';

/**
 * Order status history (#217): one append-only row per status transition, written in the same
 * transaction as the compare-and-set that moves the order. The staff Order 360 timeline starts
 * here. Additive only.
 *
 * Backfill is not possible: the previous status of every existing order was never recorded, so
 * history begins the day this ships. Older orders simply have no rows.
 */
export class OrderStatusHistory1700000000008 implements MigrationInterface {
  name = 'OrderStatusHistory1700000000008';

  public async up(queryRunner: QueryRunner): Promise<void> {
    await queryRunner.query(`
      CREATE TYPE "order_status_history_actor" AS ENUM (
        'CUSTOMER',
        'RESTAURANT',
        'DRIVER',
        'SYSTEM',
        'STAFF'
      );
    `);

    await queryRunner.query(`
      CREATE TABLE "order_status_history" (
        "id" uuid NOT NULL DEFAULT gen_random_uuid(),
        "orderId" uuid NOT NULL,
        "from" "order_status",
        "to" "order_status" NOT NULL,
        "actorType" "order_status_history_actor" NOT NULL,
        "actorId" uuid,
        "reason" character varying(300),
        "at" TIMESTAMPTZ NOT NULL DEFAULT now(),
        CONSTRAINT "PK_order_status_history" PRIMARY KEY ("id"),
        CONSTRAINT "FK_order_status_history_order" FOREIGN KEY ("orderId") REFERENCES "orders" ("id") ON DELETE CASCADE
      );
    `);

    // The timeline and the per-order reads are always by order, oldest first.
    await queryRunner.query(`
      CREATE INDEX "IDX_order_status_history_order_at"
      ON "order_status_history" ("orderId", "at");
    `);
  }

  public async down(queryRunner: QueryRunner): Promise<void> {
    await queryRunner.query(`DROP TABLE IF EXISTS "order_status_history";`);
    await queryRunner.query(`DROP TYPE IF EXISTS "order_status_history_actor";`);
  }
}

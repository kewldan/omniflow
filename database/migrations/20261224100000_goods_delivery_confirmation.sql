-- Fragment does not credit Stars at the moment a purchase is submitted: after
-- new gifts are released it can take minutes, and the payment is already on
-- chain. A delivery that has paid but whose Stars are not yet visible in
-- Fragment's Stars history therefore waits in `confirming`, checked every
-- minute, and becomes `delivered` only once the transaction appears there.

ALTER TABLE goods_deliveries
    ADD COLUMN accepted_at timestamp with time zone,
    ADD COLUMN next_confirmation_at timestamp with time zone,
    ADD COLUMN confirmation_attempts integer DEFAULT 0 NOT NULL;

ALTER TABLE goods_deliveries
    DROP CONSTRAINT goods_deliveries_status_known;

ALTER TABLE goods_deliveries
    ADD CONSTRAINT goods_deliveries_status_known CHECK (status = ANY (ARRAY[
        'pending'::text, 'submitted'::text, 'confirming'::text, 'delivered'::text,
        'failed'::text, 'cancelled'::text, 'needs_review'::text
    ]));

ALTER TABLE goods_deliveries
    ADD CONSTRAINT goods_deliveries_confirmation_attempts_nonnegative
        CHECK (confirmation_attempts >= 0);

CREATE INDEX goods_deliveries_confirming_due_idx
    ON goods_deliveries USING btree (next_confirmation_at)
    WHERE status = 'confirming';

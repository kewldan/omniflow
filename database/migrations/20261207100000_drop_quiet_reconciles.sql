-- Every fifteen minutes the scheduler reconciles each live entitlement, and
-- until now each pass kept an operation row and a history row even when
-- Remnawave already agreed and nothing was corrected: about twenty thousand
-- rows a day that only say a timer fired. The worker no longer keeps them
-- (quietReconcile); this drops the ones already written.
--
-- A past reconcile counts as quiet on the same terms the worker uses, as far
-- as the rows tell: it succeeded on its first attempt, its history holds
-- nothing but that success, and no drift was opened for its entitlement while
-- it ran. Every other operation, and every reconcile that corrected or retried
-- something, is kept.

-- History is read by operation, and deleting an operation checks its history:
-- without this index each of those is a scan of the whole table.
CREATE INDEX fulfillment_history_operation_id_idx ON fulfillment_history (operation_id);

-- Fresh statistics let the planner pick hash anti-joins below; with stale ones
-- it chose a nested loop that took minutes on production's quarter million
-- rows, against under a second.
ANALYZE fulfillment_operations;
ANALYZE fulfillment_history;
ANALYZE entitlement_drifts;

CREATE TEMPORARY TABLE quiet_reconciles AS
SELECT f.id
FROM fulfillment_operations f
WHERE f.operation = 'reconcile' AND f.status = 'succeeded' AND f.attempt_count = 1
  AND NOT EXISTS (
    SELECT 1 FROM fulfillment_history h WHERE h.operation_id = f.id AND h.status <> 'succeeded'
  )
  AND NOT EXISTS (
    SELECT 1 FROM entitlement_drifts d
    WHERE d.entitlement_id = f.entitlement_id
      AND d.detected_at BETWEEN f.created_at AND coalesce(f.completed_at, f.updated_at)
  );

DELETE FROM fulfillment_history h USING quiet_reconciles q WHERE h.operation_id = q.id;
DELETE FROM fulfillment_operations f USING quiet_reconciles q WHERE f.id = q.id;
DROP TABLE quiet_reconciles;

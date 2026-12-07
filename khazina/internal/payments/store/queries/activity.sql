-- name: SumSucceededByQuarterHour :many
SELECT currency,
       date_bin('15 minutes', succeeded_at, '2000-01-01 00:00:00+00')::timestamptz AS bucket,
       count(*)::bigint AS payments,
       sum(amount_minor)::bigint AS amount_minor
FROM payment_intents
WHERE account_id = sqlc.arg(account_id)
  AND environment = sqlc.arg(environment)
  AND status = 'succeeded'
  AND succeeded_at >= sqlc.arg(from_time)::timestamptz
  AND succeeded_at < sqlc.arg(to_time)::timestamptz
GROUP BY currency, bucket;

-- name: CountPaymentIntentsNeedingAttention :one
SELECT count(*)::bigint FROM payment_intents pi
WHERE pi.account_id = sqlc.arg(account_id)
  AND pi.environment = sqlc.arg(environment)
  AND pi.created_at >= sqlc.arg(since)::timestamptz
  AND (
    (pi.status = 'requires_payment_method' AND EXISTS (
      SELECT 1 FROM payment_attempts a WHERE a.payment_intent_id = pi.id AND a.status = 'failed'
    ))
    OR (pi.status = 'processing' AND pi.updated_at < sqlc.arg(stuck_before)::timestamptz)
  )
  AND NOT EXISTS (
    SELECT 1 FROM checkout_sessions d
    WHERE d.payment_intent_id = pi.id AND d.status = 'open' AND d.expires_at <= sqlc.arg(now)::timestamptz
  );

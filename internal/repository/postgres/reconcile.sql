-- All monetary aggregates remain numeric inside PostgreSQL.
WITH postings AS (
    SELECT o.id, count(e.id) AS entries, coalesce(sum(e.amount_delta), 0) AS net,
           count(*) FILTER (WHERE e.account_id = o.source_account_id) AS debits,
           count(*) FILTER (WHERE e.account_id = o.destination_account_id) AS credits,
           bool_or(e.account_id = o.source_account_id AND e.amount_delta::numeric <> -o.amount::numeric
                OR e.account_id = o.destination_account_id AND e.amount_delta <> o.amount) AS wrong_amount
    FROM operations o LEFT JOIN ledger_entries e ON e.operation_id = o.id
    GROUP BY o.id
), issues(invariant, object_id) AS (
    SELECT 'SYSTEM_ACCOUNT_COUNT', 'system'
    WHERE (SELECT count(*) FROM accounts WHERE account_type = 'system') <> 1
    UNION ALL
    SELECT 'TOTAL_BALANCE', 'all_accounts'
    WHERE (SELECT coalesce(sum(balance),0) FROM accounts) <> 0
    UNION ALL
    SELECT 'BALANCE_RANGE', id::text FROM accounts
    WHERE (account_type = 'user' AND balance NOT BETWEEN 0 AND 1000000000000)
       OR (account_type = 'system' AND balance NOT BETWEEN -1000000000000000 AND 1000000000000000)
    UNION ALL
    SELECT 'ACCOUNT_OWNER', a.id::text FROM accounts a LEFT JOIN users u ON u.id = a.user_id
    WHERE (a.account_type = 'user' AND u.id IS NULL)
       OR (a.account_type = 'system' AND a.user_id IS NOT NULL)
       OR a.account_type NOT IN ('user','system')
    UNION ALL
    SELECT 'ACCOUNT_CURRENCY', id::text FROM accounts WHERE currency <> 'RUB'
    UNION ALL
    SELECT 'ACCOUNT_BALANCE', a.id::text
    FROM accounts a LEFT JOIN ledger_entries e ON e.account_id = a.id
    GROUP BY a.id HAVING a.balance <> coalesce(sum(e.amount_delta),0)
    UNION ALL
    SELECT 'ORPHAN_ENTRY', e.id::text FROM ledger_entries e
    LEFT JOIN operations o ON o.id = e.operation_id
    LEFT JOIN accounts a ON a.id = e.account_id
    WHERE o.id IS NULL OR a.id IS NULL
    UNION ALL
    SELECT 'ENTRY_COUNT', id::text FROM postings WHERE entries <> 2
    UNION ALL
    SELECT 'ENTRY_SUM', id::text FROM postings WHERE net <> 0
    UNION ALL
    SELECT 'ENTRY_ACCOUNTS', id::text FROM postings WHERE debits <> 1 OR credits <> 1 OR entries <> 2
    UNION ALL
    SELECT 'ENTRY_AMOUNT', id::text FROM postings WHERE wrong_amount
    UNION ALL
    SELECT 'OPERATION_CURRENCY', id::text FROM operations WHERE currency <> 'RUB'
    UNION ALL
    SELECT 'OPERATION_PARTIES', o.id::text FROM operations o
    LEFT JOIN accounts src ON src.id = o.source_account_id
    LEFT JOIN accounts dst ON dst.id = o.destination_account_id
    LEFT JOIN users actor ON actor.id = o.initiated_by
    WHERE o.source_account_id = o.destination_account_id OR o.amount NOT BETWEEN 1 AND 100000000
       OR o.operation_type NOT IN ('transfer','top_up','reversal')
       OR src.id IS NULL OR dst.id IS NULL OR actor.id IS NULL
       OR dst.account_type <> 'user'
       OR src.account_type <> CASE WHEN o.operation_type = 'top_up' THEN 'system' ELSE 'user' END
       OR (o.operation_type = 'transfer' AND src.user_id IS DISTINCT FROM o.initiated_by)
       OR (o.operation_type IN ('top_up','reversal') AND actor.role <> 'admin')
    UNION ALL
    SELECT 'REVERSAL', r.id::text FROM operations r
    LEFT JOIN operations o ON o.id = r.original_operation_id
    WHERE (r.operation_type = 'reversal' AND
        (o.id IS NULL OR o.operation_type <> 'transfer' OR r.amount <> o.amount
         OR r.source_account_id <> o.destination_account_id
         OR r.destination_account_id <> o.source_account_id OR r.currency <> o.currency))
       OR (r.operation_type <> 'reversal' AND r.original_operation_id IS NOT NULL)
    UNION ALL
    SELECT 'DUPLICATE_REVERSAL', original_operation_id::text FROM operations
    WHERE original_operation_id IS NOT NULL GROUP BY original_operation_id HAVING count(*) > 1
    UNION ALL
    SELECT 'KEY_COUNT', o.id::text FROM operations o
    LEFT JOIN idempotency_keys k ON k.operation_id = o.id
    GROUP BY o.id HAVING count(k.id) <> 1
    UNION ALL
    SELECT 'KEY_LINK', k.id::text FROM idempotency_keys k
    LEFT JOIN operations o ON o.id = k.operation_id
    WHERE o.id IS NULL OR k.actor_id <> o.initiated_by OR k.operation_type <> o.operation_type
    UNION ALL
    SELECT 'DUPLICATE_KEY', min(id::text) FROM idempotency_keys
    GROUP BY actor_id, operation_type, idempotency_key HAVING count(*) > 1
    UNION ALL
    -- Recompute the v1 fingerprint independently using network byte order.
    SELECT 'KEY_FINGERPRINT', k.id::text FROM idempotency_keys k
    JOIN operations o ON o.id = k.operation_id
    WHERE k.request_fingerprint IS DISTINCT FROM sha256(
        convert_to('v1','UTF8') || decode('00','hex') ||
        convert_to(o.operation_type,'UTF8') || decode('00','hex') ||
        convert_to(o.currency,'UTF8') || decode('00','hex') || uuid_send(o.initiated_by) ||
        CASE o.operation_type
            WHEN 'transfer' THEN uuid_send(o.source_account_id) || uuid_send(o.destination_account_id) || int8send(o.amount)
            WHEN 'top_up' THEN uuid_send(o.destination_account_id) || int8send(o.amount)
            WHEN 'reversal' THEN uuid_send(o.original_operation_id)
        END)
)
SELECT invariant, object_id, count(*) OVER () AS total
FROM issues ORDER BY invariant, object_id LIMIT 100

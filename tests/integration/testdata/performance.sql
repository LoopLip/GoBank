-- Disposable Testcontainers fixture. No permanent changes to the schema.
INSERT INTO users(id,email,password_hash,role)
SELECT md5('user-'||n)::uuid, 'bench'||n||'@example.org', 'fixture',
       CASE WHEN n=0 THEN 'admin' ELSE 'user' END
FROM generate_series(0,1000) n;

INSERT INTO accounts(id,user_id)
SELECT md5('acct-'||n)::uuid, md5('user-'||((n+1)/2))::uuid
FROM generate_series(1,2000) n;

INSERT INTO operations(operation_type,source_account_id,destination_account_id,amount,initiated_by)
SELECT 'top_up', s.id, a.id, 10000000, md5('user-0')::uuid
FROM accounts a CROSS JOIN accounts s
WHERE a.account_type='user' AND s.account_type='system';

-- 5,000 transfers on one pair and 45,000 distributed over 999 more pairs.
WITH pairs AS (
    SELECT n, CASE WHEN n<=5000 THEN 1 ELSE 2+(n-5001)%999 END AS u
    FROM generate_series(1,50000) n
)
INSERT INTO operations(operation_type,source_account_id,destination_account_id,amount,initiated_by,created_at)
SELECT 'transfer',md5('acct-'||(2*u-1))::uuid,md5('acct-'||(2*u))::uuid,1,
       md5('user-'||u)::uuid,
       now() + n * interval '1 microsecond'
FROM pairs;

INSERT INTO ledger_entries(operation_id,account_id,amount_delta,created_at)
SELECT id,source_account_id,-amount,created_at FROM operations
UNION ALL
SELECT id,destination_account_id,amount,created_at FROM operations;

UPDATE accounts a SET balance=t.total
FROM (SELECT account_id,sum(amount_delta) AS total FROM ledger_entries GROUP BY account_id) t
WHERE a.id=t.account_id;

INSERT INTO idempotency_keys(actor_id,operation_type,idempotency_key,operation_id,request_fingerprint)
SELECT initiated_by,operation_type,id::text,id,sha256(
    convert_to('v1','UTF8') || decode('00','hex') ||
    convert_to(operation_type,'UTF8') || decode('00','hex') ||
    convert_to(currency,'UTF8') || decode('00','hex') || uuid_send(initiated_by) ||
    CASE WHEN operation_type='transfer' THEN uuid_send(source_account_id) ELSE ''::bytea END ||
    uuid_send(destination_account_id) || int8send(amount))
FROM operations;

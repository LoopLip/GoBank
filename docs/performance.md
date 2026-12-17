# Performance

Run `make plans` and `make load` separately with Go and Docker Linux containers. Testcontainers starts PostgreSQL, applies migrations and loads [synthetic data](../tests/integration/testdata/performance.sql) independently of DATABASE_URL. Read PROFILE lines. Go ns/op describes a whole profile. Setup, warm-up and reconciliation are excluded from request timing.

## Environment and workload

Local run on 16 December 2026, Windows amd64, Intel Core i5-12400F, 12 logical CPUs, Go 1.26.12, Docker Desktop Engine 29.5.3 with 12 CPUs and 15.5 GiB, PostgreSQL 17.11 Alpine pinned in [database_test.go](../tests/integration/database_test.go). Client and server share a Go process. Loopback HTTP includes routing and JWT verification. Logging, password login, TLS and external proxies are excluded.

Each pool starts with a separate database of 1,001 users, 2,001 accounts including system, 2,000 top-ups of 10,000,000 kopecks, 50,000 transfers, 104,000 entries and 52,000 keys. VACUUM ANALYZE and reconciliation follow seeding.

Eight clients start together and each issue 100 sequential requests without pauses. Latency spans request creation through response decoding and validation. Percentiles use nearest rank. RPS divides successes by elapsed seconds. Reads require 200 and new transfers require 201. Each transfer uses 100 kopecks and a unique key. The test checks operation growth. Default per-transfer and daily caps are 100,000,000 and 500,000,000. The transaction budget is five seconds with up to two retries.

- A reads eight account balances.
- B transfers across eight independent pairs.
- C uses one source and eight recipients.
- D uses one pair with four clients per direction.
- E-statement reads 20 entries for an account with a top-up and 5,000 outgoing transfers. E-limits reads usage for the same account with all 5,000 transfers in the UTC day.

## HTTP measurements

Latency columns are in milliseconds.

| Pool | Scenario | OK | Rejected | Errors | Seconds | RPS | Mean | p50 | p95 | p99 |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| 4 | A | 800 | 0 | 0 | 0.1272 | 6290.77 | 1.250 | 1.274 | 1.961 | 2.357 |
| 4 | B | 800 | 0 | 0 | 0.9626 | 831.10 | 9.567 | 9.382 | 11.434 | 12.833 |
| 4 | C | 800 | 0 | 0 | 2.1933 | 364.75 | 21.829 | 21.847 | 25.012 | 28.239 |
| 4 | D | 800 | 0 | 0 | 2.4336 | 328.73 | 24.246 | 22.081 | 41.482 | 47.489 |
| 4 | E-statement | 800 | 0 | 0 | 0.3652 | 2190.60 | 3.603 | 3.444 | 5.253 | 8.190 |
| 4 | E-limits | 800 | 0 | 0 | 0.2847 | 2810.36 | 2.821 | 2.791 | 3.728 | 4.925 |
| 12 | A | 800 | 0 | 0 | 0.0908 | 8806.77 | 0.892 | 0.794 | 1.539 | 2.149 |
| 12 | B | 800 | 0 | 0 | 0.7040 | 1136.30 | 6.984 | 6.295 | 12.259 | 18.236 |
| 12 | C | 800 | 0 | 0 | 2.1745 | 367.90 | 21.652 | 21.453 | 25.661 | 31.768 |
| 12 | D | 800 | 0 | 0 | 2.1616 | 370.10 | 21.497 | 21.357 | 25.246 | 27.416 |
| 12 | E-statement | 800 | 0 | 0 | 0.2648 | 3020.79 | 2.601 | 2.436 | 3.952 | 5.968 |
| 12 | E-limits | 800 | 0 | 0 | 0.2226 | 3593.14 | 2.163 | 2.030 | 3.642 | 5.765 |

All 9,600 requests succeeded, including 4,800 new transfers. Reconciliation found zero violations after each scenario. Per pool the operation count progressed from 52,000 after A through 52,800 after B and 53,600 after C to 54,400 after D and both E reads, ending with 108,800 entries.

Increasing pool size raised independent throughput while p99 rose from 12.83 to 18.24 ms. Shared-source throughput stayed near 365–368 requests/s as writers waited on one row. One run per configuration cannot establish capacity or optimal pool size.

## Query plans

[TestQueryPlans](../tests/integration/plans_test.go) captures pgx SQL and parameters and runs EXPLAIN (ANALYZE, BUFFERS) after execution. Data may be cached. Root shared hits include repeated visits. Server execution time differs from client latency.

| Query | Access path | ms | Shared hits |
|---|---|---:|---:|
| Balance | accounts_pkey | 0.028 | 3 |
| Statement, 20 entries | entries_history, operations_pkey, accounts_pkey | 0.124 | 67 |
| Previous owner history | operations_history and correlated EXISTS | 26.185 | 38552 |
| Current owner history | accounts_owner_history and directional BitmapOr | 0.337 | 109 |
| Daily spend | Bitmap Heap Scan via operations_outgoing | 0.917 | 153 |
| Limits with ownership | accounts_pkey and operations_outgoing | 5.232 | 156 |
| Experimental daily index | Index Only Scan, zero heap fetches | 0.539 | 34 |

History.Operations at 108faca and the current query used separate containers with the same generator. For an owner with two accounts the old query checked 19,026 candidates and discarded 19,006 to return 20. The new join starts from owned accounts, combines operations_outgoing and operations_incoming via BitmapOr and removes self-transfer duplicates with DISTINCT. Larger histories may increase sort and deduplication cost. The admin list can use operations_history directly.

## Index choices

Leading equality columns narrow owner, account and directional lookups. Date and UUID stabilize ties. Unique indexes already cover IDs, normalized email, operation/account pairs, scoped keys and original references.

A disposable partial index on `(source_account_id, created_at) INCLUDE (amount) WHERE operation_type = 'transfer'` reduced buffer visits after vacuum. Fresh rows may require heap checks. It would cover 50,000 of 52,000 operations and add storage, WAL and insert work. Write impact was unmeasured, so migrations omit it. Sequential scans can be appropriate for small tables and full reconciliation.

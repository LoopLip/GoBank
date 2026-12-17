# Transaction boundaries

Transfers.Transfer calls Runner.Write with a single pgx.Tx per attempt. The service returns a new posting only after successful commit.

```mermaid
sequenceDiagram
  participant C as Client
  participant H as HTTP handler
  participant S as Transfer service
  participant P as PostgreSQL
  C->>H: POST transfer with Bearer token and key
  H->>S: Actor, accounts, amount and key
  S->>P: BEGIN READ COMMITTED and reserve key
  alt New valid request
    S->>P: SELECT accounts ORDER BY id FOR UPDATE
    P-->>S: Locked accounts and database time
    S->>S: Check owner and account rules
    S->>P: Read outgoing spend for UTC day
    S->>S: Validate limits and balances
    S->>P: Insert operation and entries, update balances
  else Matching replay
    S->>P: Read existing operation
  end
  S->>P: COMMIT
  P-->>S: Success
  S-->>H: Operation and replay flag
  H-->>C: 201 or 200
```

## Visibility and lock order

MVCC gives each READ COMMITTED statement a snapshot. A plain read can observe a previous committed balance while a writer holds a row lock. FOR UPDATE waits for a conflicting writer and can return its updated row. Locks last through transaction end.

```mermaid
flowchart LR
  AB[Transfer A to B] --> First[Lock lower UUID]
  BA[Transfer B to A] --> First
  First --> Second[Lock higher UUID]
  Second --> Check[Check and post in requested direction]
  Check --> End[Commit or rollback releases both]
```

Ledger.LockPair orders UUIDs regardless of direction. After waiting, the service uses database clock_timestamp and a separate statement for daily spend. A sum computed on the snapshot from before the wait could miss a committed debit. All writers must follow this protocol. The same timestamp determines the UTC interval and posting time.

## ACID and failures

Atomicity covers reservation, operation, entries and balances. Consistency relies on domain checks, constraints and the shared locking protocol. Isolation combines statement snapshots with row locks. Durability relies on PostgreSQL WAL and storage settings. Reconciliation uses a stable read-only REPEATABLE READ snapshot. SERIALIZABLE can reject conflicting schedules and would also require retry handling.

Common ordering reduces deadlock risk. Runner retries the entire transaction only for PostgreSQL deadlock (40P01) or serialization failure (40001), by default up to two retries within five seconds. Business failures roll back without automatic retry. A lost connection during COMMIT can leave the outcome unknown. Resubmit the same payload and key. A fresh key could debit the source twice.

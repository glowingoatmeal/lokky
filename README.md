# lokky

Single-node lock service and versioned key/value store over HTTP and JSON. Written in Go, no dependencies. No replication, see [Distribution model](#distribution-model).

Every key has a version. A write must include the current version, or it fails. Each write raises the version.

- [Run as a server](#run-as-a-server)
- [Use as a library](#use-as-a-library)
- [Fencing tokens](#fencing-tokens): protect your database from old lock holders
- [When not to use lokky](#when-not-to-use-lokky): alternatives

> Experimental. See [Limitations](#limitations).

## Run as a server

Install and start (needs Go 1.27):

```sh
go install github.com/glowingoatmeal/lokky/cmd/lokky@latest
lokky -addr 127.0.0.1:7070
```

Create a key. Without a version, the key must not exist:

```sh
curl localhost:7070/v1/put -d '{"key":"greeting","value":"hello"}'
# 200 OK
```

Read it:

```sh
curl localhost:7070/v1/get -d '{"key":"greeting"}'
# {"value":"hello","version":"0-1"}
```

Update it. Send the version from `get`:

```sh
curl localhost:7070/v1/put -d '{"key":"greeting","value":"hi","version":"0-1"}'
# 200 OK
```

### API

| Request | Body | Success |
| --- | --- | --- |
| `POST /v1/get` | `{"key":"greeting"}` | `200 {"value":"hello","version":"0-1"}` |
| `POST /v1/put` | `{"key":"greeting","value":"hi","version":"0-1"}` | `200`, empty body |

`put` also accepts `ttl_ms`. After this time, the server clears the value and raises the version:

```sh
curl localhost:7070/v1/put -d '{"key":"session","value":"abc","ttl_ms":30000}'
```

A version has two parts: `epoch-number`. The number goes up with each write to the key. The epoch comes from the `-epoch` flag, 0 by default. See [Fencing tokens](#fencing-tokens).

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `bad_request` | The JSON is not valid. |
| 400 | `invalid_key` | The key is empty. |
| 404 | `no_key` | The key does not exist. |
| 409 | `version_mismatch` | The version does not match. The server wrote nothing. |
| 413 | `too_large` | The body is over 1 MiB. |

Errors look like `{"code":"no_key","message":"..."}`. Keys and values must be valid UTF-8.

## Use as a library

```sh
go get github.com/glowingoatmeal/lokky
```

| Package | Contents |
| --- | --- |
| `lokky` | `KV` interface, errors and in-memory store |
| `lokky/client` | HTTP client and lock |
| `lokky/server` | HTTP handler |

### Lock

Needs a running lokky server. Programs that use the same lock name exclude each other.

```go
lokkyClient, err := client.New("http://localhost:7070")
if err != nil {
	return err
}

lock := lokkyClient.NewLock("nightly-report")
lease, err := lock.Acquire(ctx)
if err != nil {
	return err
}
defer lease.Release(context.WithoutCancel(ctx))

ctx = lease.Context() // ends if the client loses the lock
return doWork(ctx)
```

`Acquire` waits for the lock. `TryAcquire` does not wait and returns `client.ErrHeld` if another client holds the lock.

The lease renews itself until `Release`. If the holder crashes, the server frees the lock after 30 seconds. Set another time with `client.WithTTL`.

If the client loses the lock, `lease.Context()` ends with the cause `client.ErrLost`. Stop the work.

### Key/value client

```go
if err := lokkyClient.Put(ctx, "greeting", "hello", lokky.Version{}); err != nil {
	return err
}
value, version, err := lokkyClient.Get(ctx, "greeting")
if err != nil {
	return err
}
err = lokkyClient.Put(ctx, "greeting", value+"!", version)
```

| Error | Meaning |
| --- | --- |
| `lokky.ErrNoKey` | The key does not exist. |
| `lokky.ErrVersion` | The version does not match. Put wrote nothing. |
| `lokky.ErrInvalidTTL` | The TTL is negative or over 49 days. |
| `lokky.ErrMaybe` | The server may or may not have applied the write. Call `Get` to check. |

The client retries network errors and 5xx responses until the context ends. Set a deadline.

### Add lokky to your HTTP service

`NewHandler` returns an `http.Handler`. `requireAuth` is your middleware.

```go
mux := http.NewServeMux()
mux.HandleFunc("GET /health", healthHandler)

lokkyHandler := server.NewHandler(lokky.NewStore())
mux.Handle("/lokky/", requireAuth(http.StripPrefix("/lokky", lokkyHandler)))
```

Clients use the prefix in the URL: `client.New("https://example.com/lokky")`. To send credentials, pass your own HTTP client with `client.WithHTTPClient`.

### Build your own API on top

Use the store in your handlers.

```go
var store lokky.KV = lokky.NewStore()

mux.HandleFunc("GET /settings/{name}", func(writer http.ResponseWriter, request *http.Request) {
	value, _, err := store.Get(request.Context(), request.PathValue("name"))
	if errors.Is(err, lokky.ErrNoKey) {
		http.Error(writer, "setting not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(writer, "internal error", http.StatusInternalServerError)
		return
	}
	fmt.Fprint(writer, value)
})
```

`lokky.NewStore()` keeps the data in your process. To share data between instances of your service, run one lokky server and use `client.New(...)` as the store.

To use your own storage, implement `lokky.KV`.

## Fencing tokens

*Bring your own DB*

If all your work fits in one database transaction, use the database's own locks. You don't need lokky.

Use lokky when the work takes longer than you want to keep a transaction open. For example, a job downloads orders from a slow API for ten minutes and then saves a report. The client holds the lokky lock for the whole job and renews it in the background, so the job can run longer than the 30-second TTL. The database locks the row only during the final `UPDATE`.

There is one case to handle. Client A runs the job and freezes before the `UPDATE`. A frozen client cannot renew, so its lock expires after 30 seconds. Client B runs the job and saves a newer report. Then A wakes up and runs its `UPDATE`. For the database this is a normal update, so it replaces the newer report with the old one.

To prevent this, store the lock version in the same row as the report. B got the lock after A, so B has a higher version. When A tries to save, the database sees a higher version in the row and skips the update. A version used this way is called a fencing token.

The version is in `lease.Version`. Add `epoch` and `version` columns to your table and check them in each write:

```go
result, err := db.ExecContext(ctx, `
	UPDATE reports SET data = $1, epoch = $2, version = $3
	WHERE id = $4 AND (epoch, version) <= ($2, $3)`,
	data, lease.Version.Epoch, lease.Version.Number, reportID)
```

If the update changes 0 rows, a newer holder wrote first. Stop the work.

### Set the epoch

A restart drops all locks and resets version numbers. The epoch keeps versions going up across restarts, so fencing tokens from before the restart stay valid for comparison. Pass a higher `-epoch` on each start: `8-1` is higher than `7-500`. Without the flag, do not use versions as fencing tokens.

Example with the epoch in Postgres:

```sql
CREATE TABLE lokky_epoch (epoch bigint NOT NULL);
INSERT INTO lokky_epoch VALUES (0);
```

```sh
#!/bin/sh
set -eu
epoch=$(psql "$DATABASE_URL" -qtAc "UPDATE lokky_epoch SET epoch = epoch + 1 RETURNING epoch")
exec lokky -addr 0.0.0.0:7070 -epoch "$epoch"
```

If the database is down, the script stops and lokky does not start.

If you mount lokky in your own service, use `lokky.NewStore(lokky.WithEpoch(epoch))`.

### Kubernetes

- Use the script as the container command. Kubernetes restarts a crashed container with the same flags, so do not write a fixed `-epoch` in the YAML.
- Run one replica in a StatefulSet. A Deployment runs the old and the new pod together during an update. Set `strategy: Recreate` if you use one.

## When not to use lokky

| Your case | Use instead |
| --- | --- |
| All the work fits in one database transaction | Row locks, for example `SELECT ... FOR UPDATE` |
| You already run Postgres and have a few long jobs | Advisory locks (`pg_advisory_lock`). Each lock keeps one database connection open for the whole job. |
| Workers take jobs from a table | `SELECT ... FOR UPDATE SKIP LOCKED`, or a job queue |
| All the code runs in one process | `sync.Mutex` |
| All the processes run on one machine | A file lock (`flock`) |
| A Kubernetes CronJob must not overlap with its previous run | `concurrencyPolicy: Forbid` |
| Locks must keep working when a server fails | etcd, Consul or ZooKeeper |
| Data must survive a restart | A database, or etcd |
| You already run Redis | A Redis lock (`SET key value NX PX 30000`). You have to write the renewal and the safe release yourself, or use a library. |

Use lokky when you need a lock between several machines and don't want to run Redis or etcd only for that. lokky is one small binary, or a handler inside your own Go service.

A restart of the lokky server drops all locks. With an [epoch](#set-the-epoch), versions still go up after the restart, so your database can reject writes from clients that held a lock before it. The locks themselves are lost, because there is no replication, so a job can run twice at the same time for a few seconds, until the first client notices and stops. This is fine for jobs that are safe to run twice, such as refreshing a cache, building a report or deleting old files. If the job writes to a database, add [fencing tokens](#fencing-tokens). Do not use lokky if a second run does damage that you cannot reject or undo, such as charging a customer twice.

## Distribution model

| Property | Support |
| --- | --- |
| Clients | Many, on any machine that can reach the server |
| Server | Single node |
| Consistency | Linearizable reads and writes |
| Replication | No |
| Sharding | No |
| Failover | No. The server is a single point of failure. |
| Durability | No. The server keeps data in memory only. |

**Server unavailable:** clients cannot acquire or release locks. A holder loses its lock when it cannot renew the lease within the TTL.

**Server restart:** the server loses all locks. Another client can acquire a lock immediately. The old holder notices at its next renewal, within a third of the TTL. If two holders can corrupt data, use [fencing tokens](#fencing-tokens).

## Limitations

- Two clients can hold the same lock for a short time after a lease expires. Use [fencing tokens](#fencing-tokens).
- No limit on the number of keys. Many writes can use up the server memory.
- No authentication. The server listens on localhost by default.
- No fairness. Any waiter can get the lock next.

## License

[MIT](LICENSE)

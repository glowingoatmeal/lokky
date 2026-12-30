# lokky

Single-node lock service and versioned key/value store over HTTP and JSON. Written in Go, no dependencies.

lokky coordinates clients on different machines. The service itself runs on one node and does not replicate data. See [Distribution model](#distribution-model).

Every key has a version. A write must include the current version, or it fails. Each write raises the version. The lock uses this.

Two ways to use it:

- [Run as a server](#run-as-a-server): start the binary.
- [Use as a library](#use-as-a-library): use the client and lock in your Go program, or build lokky into your own HTTP service.

**Bring your own DB.** lokky decides who works, your database keeps the data. Lock versions work as [fencing tokens](#bring-your-own-db), so your database can reject late writes.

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

A version has two parts: `epoch-number`. The number goes up with each write to the key. The epoch comes from the `-epoch` flag, 0 by default. See [Bring your own DB](#bring-your-own-db).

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

The lease renews itself until `Release`. If the holder crashes, the server frees the lock after 30 seconds. Change this with `client.WithTTL`.

The client can lose the lock, for example when it cannot reach the server. `lease.Context()` then ends with the cause `client.ErrLost`. Stop the work when this happens.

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

`NewHandler` returns an `http.Handler`. Mount it next to your own routes. `requireAuth` is your middleware.

```go
mux := http.NewServeMux()
mux.HandleFunc("GET /health", healthHandler)

lokkyHandler := server.NewHandler(lokky.NewStore())
mux.Handle("/lokky/", requireAuth(http.StripPrefix("/lokky", lokkyHandler)))
```

Clients use the prefix in the URL: `client.New("https://example.com/lokky")`. To send credentials, pass your own HTTP client with `client.WithHTTPClient`.

### Build your own API on top

Use the store in your handlers and choose your own routes, formats and errors.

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

`lokky.NewStore()` keeps the data inside your service. If you run several instances of your service, they need to share data, so run one lokky server and use `client.New(...)` as the store. Both implement `lokky.KV`.

To use your own storage, implement `lokky.KV`.

## Bring your own DB

A lock holder can freeze, lose its lock and then wake up and write. lokky cannot stop this write, because it goes to your database. Your database can stop it with a fencing token: a number that is higher for each new holder.

`lease.Version` is this token. Add `epoch` and `version` columns to your table, and check them in each write:

```go
result, err := db.ExecContext(ctx, `
	UPDATE reports SET data = $1, epoch = $2, version = $3
	WHERE id = $4 AND (epoch, version) <= ($2, $3)`,
	data, lease.Version.Epoch, lease.Version.Number, reportID)
```

If the update changes 0 rows, a newer holder wrote first. Stop the work.

### Set the epoch

A restart resets version numbers. Pass a higher `-epoch` on each start, so new versions are always higher than old ones: `8-1` is higher than `7-500`. Without the flag, do not use versions as fencing tokens.

lokky does not care where the number comes from. For example, keep it in the same database:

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

**Server restart:** the server loses all locks. Another client can acquire a lock at once, but the old holder only notices at its next renewal, up to a third of the TTL later. If two holders can corrupt data, use [fencing tokens](#bring-your-own-db).

If you need high availability, use a replicated system such as etcd, Consul or ZooKeeper.

## Limitations

- A lease does not stop a paused process. If a holder sleeps longer than the TTL, another client can take the lock before the first one notices. Use [fencing tokens](#bring-your-own-db).
- No limit on the number of keys. Many writes can use up the server memory.
- No authentication. The server listens on localhost by default.
- No fairness. Any waiter can get the lock next.

## License

[MIT](LICENSE)

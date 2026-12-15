# Satelle 2 Server

`satelle-server-2` exposes one existing factory authority directory over HTTP.
It does not provision state, rewrite authority, change factory configuration or
run arbitrary shell commands.

## Separate server distribution

The server is optional. Build it with `make build-server` or
`go build -trimpath -buildvcs=false -o bin/ ./cmd/satelle-server-2`.
`go run ./cmd/dist -server` (`make dist-server`) produces
`dist-server/satelle-server-2-{linux,darwin,windows}-{amd64,arm64}.zip`
and `dist-server/SHA256SUMS`, independently of the CLI. Verify the archive
against the **server** manifest before extracting. Use `./satelle-server-2`
or `.\satelle-server-2.exe` in place of `go run ./cmd/satelle-server-2` below.
These local archives are unsigned; they are not a hosted deployment.

## Authority Directory

Create or configure the factory authority with local tooling first. The server
requires commissioned `state.json` and rejects credential actors not registered
in that authority. Each such actor can read the entire snapshot. Use a separate
authority for each trust boundary. Never ship state or credentials in an image.

```sh
go run ./cmd/satelle-server-2 \
  -dir /absolute/path/to/factory \
  -credentials /absolute/path/to/credentials.json
```

The credentials file is a JSON object mapping actor names to per-actor tokens:

```json
{
  "worker": "worker-token",
  "reviewer": "reviewer-token"
}
```

Factory requests are authenticated with HTTP Basic Auth. The username is the actor
and the password is that actor's token. Command bodies never choose their own
actor; the handler passes only the verified credential actor to the factory.

## Local and Remote Serving

Plain HTTP is accepted only on loopback addresses such as `127.0.0.1:27652` or
`localhost:27652`. Binding a non-loopback address without TLS fails closed.

Remote serving requires both TLS flags:

```sh
go run ./cmd/satelle-server-2 \
  -dir /absolute/path/to/factory \
  -credentials /absolute/path/to/credentials.json \
  -listen 10.0.0.12:27652 \
  -tls-cert /absolute/path/to/server.crt \
  -tls-key /absolute/path/to/server.key
```

`-test-runner /absolute/path/to/runner` installs one trusted, host-selected test
runner with `factory.ExecRunner(path)`. The path must be supplied by the
operator or local factory configuration, not by remote command data.

## Service checks and replacement

`GET /healthz` returns 200 with an empty body without authentication. It
checks only that the HTTP server is alive. An authorised client must also
check `Snapshot()` against the intended factory identity and expected work
before resuming workers. Do not log the snapshot or give worker credentials
to an infrastructure health check.

Drain workers and running checks before replacing the server. Keep the
authority and forge together on durable storage with the same absolute paths.
Back them up offline as a set. Start a single replacement, verify TLS,
check that unauthenticated snapshot access returns 401 and verify continuity
with the authenticated client. Never run two independent copies of the state.
The hosted image, first deploy and routine updates have separate owners;
see `docs/HOSTING.md` in the source.

## Go Client API

Use `pool.NewClient` with fixed actor credentials:

```go
client, err := pool.NewClient(
	"http://127.0.0.1:27652",
	pool.WithClientCredentials("worker", "worker-token"),
)
if err != nil {
	return err
}

result, err := client.Do("worker", factory.Command{Op: "claim"})
state, err := client.Snapshot()
```

`Client.Do(actor, command)` rejects any actor that differs from the client's
verified credentials before it sends the request. Server-side identity is still
derived only from the verified credential, never from request JSON.

Plain HTTP clients also fail closed for non-loopback endpoints. Use HTTPS for
remote hosts.

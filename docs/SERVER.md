# Satelle 2 Server

`satelle-server-2` exposes one existing factory authority directory over HTTP.
It does not provision state, rewrite authority, change factory configuration or
run arbitrary shell commands.

## Authority Directory

Create or configure the factory authority with local tooling first. The server
requires the directory to already exist and to contain `state.json`.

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

Each request is authenticated with HTTP Basic Auth. The username is the actor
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

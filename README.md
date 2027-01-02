# LaraOwl for Go

> **Upgrading to v0.2.0?** [Follow the upgrade checklist](RELEASE_NOTES.md#upgrade-from-v010). Update Community to v1.5.0 and migrate first, or confirm Cloud accepts security events and inventory. On older receivers, set both `LARAOWL_CAPTURE_SECURITY_EVENTS=false` and `LARAOWL_DEPENDENCY_MONITORING=false` before upgrading. Older servers may reject mixed batches.

Trace Laravel Go requests, queries, jobs and errors in LaraOwl. The core client and Laravel adapter ship in a single Go module.

**Requirements** · Go 1.27 · Tested with `go.laravel.com` v0.5.0

## Configure the service

Create an ingestion key under **Project Settings → API Keys**. For LaraOwl Cloud, set the token in the process environment before startup.

```dotenv
LARAOWL_TOKEN=your-project-ingestion-key
```

The default endpoint is `https://app.laraowl.com`. For Community, staging or private deployments, set `LARAOWL_SERVER_URL` to your own base URL before setting the token. HTTP is allowed only on loopback. The service defaults to `laravel-go` and the environment to `APP_ENV` or `production`. Use `LARAOWL_SERVICE_NAME` and `LARAOWL_ENVIRONMENT` to override these values.

## Connect Laravel Go

Run this from the application directory containing `go.mod`.

```sh
go get github.com/laraowl/laraowl-go/laravel@latest
```

Register the SDK once before building the application. Run `go mod tidy` after adding the import. The adapter installs the provider and starts background delivery automatically. It preserves existing middleware and callbacks and rejects an occupied tracer provider slot.

```go
import owlweb "github.com/laraowl/laraowl-go/laravel"

// In application setup, with the existing Laravel options
if err := owlweb.InstallFromEnv(&options); err != nil {
    return err
}
```

Import `github.com/laraowl/laraowl-go` as `owl` and use `owl.FromEnv()` and `owlweb.Install(&options, client)` if you need direct access to delivery statistics.

Laravel shuts down the provider on exit. If you manage it yourself, call `provider.Shutdown(ctx)` with a deadline and inspect `client.Stats()`. With no framework tracing, you can register `owlweb.Middleware{Client: client}` on the API or web group for request-only capture. In that mode use `owlweb.Exception(ctx, "InventoryUnavailable")`, `owlweb.Traceparent(ctx)` and `client.Close(ctx)`.

## Privacy and diagnostics

**Source code excerpts are off by default.** All other `LARAOWL_CAPTURE_*` switches default to `true`, including filtered SQL templates. Review messages, IP addresses and context before deploying. Set any capture switch to false in the service environment to disable it. Restart the service to apply changes.

Stack frames can include file names and line numbers. For source excerpts, explicitly set `LARAOWL_CAPTURE_SOURCE_CODE=true` and point `LARAOWL_SOURCE_ROOT` at readable files matching the deployed build. Keep stack capture enabled. Header filtering and field redaction still apply. The payload, query and context allowlist starts empty. Set `LARAOWL_PAYLOAD_FIELDS` to approved numeric and boolean field names only.

## Activity privacy

Set these options in the monitored service. Each defaults to `true`. Set
`LARAOWL_CAPTURE_CACHE_KEYS=false` to hide cache keys, `LARAOWL_CAPTURE_SERVER=false`
to omit server names or `LARAOWL_CAPTURE_EXECUTION_IDS=false` to omit worker and
execution identifiers. Sensitive cache keys stay redacted. Use
`LARAOWL_CAPTURE_SQL=false` to omit SQL text. Trace and span IDs still link events.

## User profiles

By default, project members can see the authenticated user's ID, name and email when available. Set these options in the monitored application before sending traffic.

```dotenv
LARAOWL_CAPTURE_USER=true
LARAOWL_CAPTURE_USER_ID=true
LARAOWL_CAPTURE_USER_NAME=true
LARAOWL_CAPTURE_USER_EMAIL=true
LARAOWL_HASH_USER_ID=false
```

Set either of the first two options to `false` to omit the profile and its request references. Name and email can be disabled separately. For pseudonymous tracking, enable `LARAOWL_HASH_USER_ID` and supply a private random `LARAOWL_USER_HASH_KEY`. The SDK uses HMAC-SHA256 and omits name and email. Without a key it omits the identity entirely. Use a different key per project and the same key across services that share an identity namespace.

Changes apply to future telemetry. Previously collected records remain until deleted or expired. Check custom logs and request fields separately.

Laravel Go supplies the authenticated ID. When only the ID is available, call `owl.Identify(r.Context(), id, name, email)` in your authenticated handler with the Laravel tracer provider installed. It reads no database tables. Existing `user.id`, `user.name` and `user.email` request span attributes also work.

## Dependency monitoring

The Laravel Go adapter schedules `laraowl:dependencies` hourly. Keep the application's scheduler running with the deployed binary. If you use the core client directly, call `client.ReportDependencies()` periodically outside request handling.

The SDK reads the Go version and linked modules using `debug.ReadBuildInfo`. It sends approved versioned modules and an omitted count. Replaced modules, private paths outside the allowlist and modules without a usable version are excluded. Module files stay local. If build information is unavailable, only runtime information may appear. Extend the built-in list with comma-separated public module paths without spaces, for example `LARAOWL_PUBLIC_PACKAGES=example.org/one,example.org/two`.

| Application setting | Default | Effect |
| --- | --- | --- |
| `LARAOWL_DEPENDENCY_MONITORING` | `true` | Send scheduled inventory reports |
| `LARAOWL_CAPTURE_RUNTIME_VERSIONS` | `true` | Include runtime versions in the inventory |
| `LARAOWL_CAPTURE_DEPENDENCIES` | `true` | Include supported package versions |
| `LARAOWL_INSTANCE_ID` | Automatic | Override the identity of this reporting instance |

Leave `LARAOWL_INSTANCE_ID` unset to use the hostname. For changing hostnames, assign a stable, distinct value to each concurrent replica of the same service, such as `web-01` and `web-02`. The inventory sends a SHA-256 digest of the identifier. Avoid secrets and customer data in this value.

The Go SDK recognizes additional public modules when a matching version and checksum are already in the local Go checksum database lookup cache. It makes no network requests. For minimal containers without this cache, approve extra modules with `LARAOWL_PUBLIC_PACKAGES`. Set `LARAOWL_DISCOVER_PACKAGES=false` to disable cache discovery. Runtime `GOPRIVATE` and `GONOSUMDB` patterns take precedence. Use `LARAOWL_EXCLUDE_PACKAGES` for comma-separated exact package names to omit, including built-in packages. Runtime and framework reporting are configured separately. Issue and notification thresholds are managed on the v1.5.0 receiver.

An unchanged inventory can send a heartbeat instead of the package list for up to 24 hours. Check **Insights → Dependencies** after the first scheduled report. The receiving server matches reported versions against its local advisory feeds. Missing coverage cannot establish that an application is free of vulnerabilities.

## Security events

`owlweb.InstallFromEnv` and `owlweb.Install` listen for Laravel Go login success, rejected credentials, login throttling, password resets and session invalidation. The error response hook recognizes wrapped `*auth.Denial` and `*rate.TooManyAttemptsError` errors and preserves the existing application responder. Reading an existing session or returning an HTTP error alone emits no security event.

Use the client passed to `owlweb.Install` for outcomes that only your application knows. For example, call this once when a second factor has actually failed.

```go
client.Security(r.Context(), owl.MFAFailed, accountID, r.IP())
```

Use empty strings for an unknown account ID or an untrusted IP. Never pass a submitted login, credentials or session IDs. The SDK accepts only the defined `owl.SecurityEvent` values.

Security events contain a fixed outcome name and trace metadata. A known account ID becomes a keyed pseudonym scoped to the ingestion token. Token rotation changes the pseudonym. Disable it with `LARAOWL_CAPTURE_USER_ID=false` or `LARAOWL_CAPTURE_USER=false`. Set `LARAOWL_CAPTURE_IP=false` to omit the client address. Set `LARAOWL_CAPTURE_SECURITY_EVENTS=false` to disable automatic and manual security events. These settings are independent of project security audits.

Set `LARAOWL_DETECT_TOKEN_EXPOSURE=true` to check for your project's exact `owl_ing_` key in response headers at the framework hook. This optional check skips Set-Cookie and stops after 16 KiB of header values. It emits `response.sensitive_data` without copying the matching header or reading the response body. It does not inspect files or detect arbitrary secrets. Leave it off for endpoints that intentionally return an ingestion key.

## Inspect a request

After registering the adapter, start the application and visit a route. Open **Requests** in LaraOwl and select an occurrence to check its trace and related events. The SDK reports the Go toolchain and Laravel module version. A local replacement may have no module version.

- **Memory** measures peak resident memory for the process on Linux and macOS. Concurrent requests share this value.
- **Response size** stays unknown for streams without a known length. The SDK never drains a stream to measure it.
- **Headers** are limited to Accept, Content-Type, Content-Length, Accept-Encoding and Content-Encoding.
- **Server** defaults to the host name. Set `LARAOWL_SERVER_NAME` to override it with a non-sensitive label. Cloud may mask the label.

## Choose what to capture

Register exactly one request integration per service. The framework provider uses Laravel's trace context and sampling. Strip untrusted `traceparent` and `tracestate` at public ingress. Go also exposes `config.Tracing.IgnoreIncomingTraces`. Only the standalone middleware uses `LARAOWL_ACCEPT_TRACEPARENT`, which defaults to false. Forward context only to trusted downstream services.

| Record | Source and fields |
| --- | --- |
| Request and outgoing request | HTTP server and client spans, method, template or peer host, status and duration |
| Query, cache, mail | Database operation and collection, cache operation and store, mailer and recipient count |
| Command, scheduled task | Exit code, task name and outcome. Go registers task listeners during installation. |
| Job attempt, queued job | Consumer and publish spans. Use `laraowl.queued` if the producer emits no span. |
| Notification | SMS or notification send span, or `laraowl.notification` with `name` and `channel` |
| Exception | Laravel report hook or `exception` span event with `exception.type` |
| User, log | Authenticated ID and leveled span events, or `laraowl.user` with `id`, optional `name` and `email`, `laraowl.log` with `level` and a static `name` |
| Custom event | `laraowl.custom` with `name` and optional `property.*` label attributes |
| Queue depth, heartbeat | Scheduled queue measurements or `laraowl.depth` with `queue` and `count`, `laraowl.heartbeat` with `slug` and `interval` in minutes |
| Security audit | Scheduled project audit or explicit `client.Audit` with a complete `SecurityAudit` snapshot |

Add explicit events on a sampled OpenTelemetry span. For Go, use `trace.SpanFromContext(ctx).AddEvent("laraowl.custom", trace.WithAttributes(attribute.String("name", "InventoryChecked")))`. For `laraowl.queued`, supply `name`, `id` and `queue`. The [shared fixtures](testdata/spans.json) list supported attributes.

Use static labels with ASCII letters, digits and `._:-`. Keep labels free of secrets and personal data. The projection excludes bindings, sensitive cache keys, unapproved query parameters and recipient addresses. Review the capture options before enabling them.

## Configuration reference

Set these variables in the monitored service before startup. The Laravel scheduler must run for the two scheduled checks.

| Environment variable | Behavior |
| --- | --- |
| `LARAOWL_ENABLED=false` | Disable the integration before constructing the client. Flow sends cannot receive an acknowledgement while disabled. |
| `LARAOWL_INGEST_BUFFER`, `LARAOWL_INGEST_TIMEOUT` | Sender capacity (1–65536, default 5000) and per-attempt timeout in seconds (0.01–60, default 5). |
| `LARAOWL_REDACT_HEADERS`, `LARAOWL_REDACT_FIELDS` | Comma-separated exclusions. These override the header and scalar field allowlists. |
| `LARAOWL_CAPTURE_IP=true` | Capture the Go connection peer. Review proxy settings before deployment. |
| `LARAOWL_CAPTURE_QUERY_STRING=true`, `LARAOWL_CAPTURE_PAYLOAD=true`, `LARAOWL_CAPTURE_CONTEXT=true` | Each switch requires explicit names in `LARAOWL_PAYLOAD_FIELDS`. Only small integers and booleans are supported. Go reads already parsed POST form fields. Supply additional approved fields via `laraowl.payload.<field>` or `laraowl.context.<field>` server span attributes. |
| `LARAOWL_MONITOR_QUEUES=default,orders` | Read pending, delayed and reserved counts every minute on the default connection when the driver supports sizes. |
| `LARAOWL_AUDIT_ROOT=/srv/app` | Once an hour, hash `go.mod` and `go.sum`, estimate dependency counts, read debug and cookie settings and check for exposed manifest names, `.env` and `debug.log` in `public/`. Use a trusted root and one publisher per project. The check does not test directory listing over HTTP. Cloud shadow storage drops audit details. |
| `LARAOWL_CAPTURE_USER=false` | Disable user records and request user IDs. By default use the authenticated ID from Go auth or a supported span attribute. |
| `LARAOWL_CAPTURE_LOG_MESSAGES=true` | Send filtered event names for leveled span events. Set to false to redact log messages. |
| `LARAOWL_CAPTURE_SQL=true` | Accept restricted query templates from sanitized `db.query.text` attributes. Set to false to report only operation and collection when the query source does not reliably parameterize SQL. |
| `LARAOWL_SAMPLE_REQUESTS`, `LARAOWL_SAMPLE_COMMANDS`, `LARAOWL_SAMPLE_TASKS`, `LARAOWL_SAMPLE_EXCEPTIONS` | Fraction from 0 to 1, default 1. The decision for each record type uses the trace ID. Other types remain independent. |
| `LARAOWL_KEEP_HTTP_ERRORS=true`, `LARAOWL_KEEP_SLOW_MS=500` | Retain request records with status 400 or above or duration at least the configured threshold. This cannot recover spans already discarded by the framework. |
| `LARAOWL_IGNORE_QUERIES`, `LARAOWL_IGNORE_CACHE`, `LARAOWL_IGNORE_MAIL`, `LARAOWL_IGNORE_NOTIFICATIONS`, `LARAOWL_IGNORE_OUTGOING` | Set a flag to `true` to suppress that category and its count. |

Counters reflect completed child spans and recorded events observed before their parent ends. Web and API group middleware measure time before, inside and after the downstream handler chain. Additional phases require measured `laraowl.bootstrap`, `laraowl.sending` or `laraowl.terminating` attributes in microseconds. Rendering, file operations, hydration and lazy loading require corresponding spans such as `view.render`, `storage.read`, `storage.write`, `model.hydrated` and `model.lazy_load`. The framework does not emit all these spans automatically. Add application instrumentation for missing operations, queue publishers and custom business events.

## Track fulfilment

Call `client.Flow(ctx, event)` from a worker. Use `FlowEvent` with stable run and event IDs, a `time.Time` occurrence time, a positive attempt, optional 32-character trace ID and one of `started`, `paid`, `queued`, `prepared`, `delivered` or `failed`. Send health with `client.FlowHealth(ctx, true)`. These methods wait for acknowledgement on the separate `/api/flows` endpoints. Keep the original event in your application outbox until acknowledged.

Set `LARAOWL_FLOW_SPOOL` to a private writable directory for automatic recovery of validated Flow transitions. The SDK writes the event before sending and replays pending files at startup and each minute. Acknowledged files are removed. Use stable IDs for deduplication. A separate directory is derived from the destination, service, environment and key, so drain it before rotating credentials. The files contain event data without the ingestion key. Monitor disk usage during outages.

## Delivery and verification

The SDK starts its own background sender with a bounded 5,000-record queue (16 MiB of encoded events). It sends up to 500 events per batch, after one second or when the payload approaches 4 MiB, with at most two telemetry requests in flight. Bodies of 16 KiB or more use gzip when smaller, with plain JSON fallback on HTTP 415.

Timeouts and transient responses (408, 429 and 5xx) allow up to three attempts with the same batch ID. Set `LARAOWL_QUEUE_RETRY=true` for up to 20 attempts. The per-attempt timeout defaults to five seconds. Queue overflow, permanent rejections or shutdown without a drain can lose records.

Set `LARAOWL_INGEST_SPOOL` to a private directory to retain transient failures on disk for automatic replay on startup and once per minute. The spool stores filtered JSON, scoped to the destination, service, environment and token. Each spool targets at most 64 batches and 32 MiB, with 24-hour expiry. Monitor sent and dropped counters and disk usage separately. Flows use a separate spool.

## Diagnose an empty dashboard

Run inside the module that depends on this SDK. Export the same environment variables as the application. The CLI does not load a .env file. For programmatic settings, call `laraowl.Doctor(ctx, cfg, true)` using the application's config.

```sh
go run github.com/laraowl/laraowl-go/cmd/laraowl-doctor
go run github.com/laraowl/laraowl-go/cmd/laraowl-doctor --test --report > doctor.json
```

Doctor checks configuration, sampling, buffer limits and pending disk batches without starting a sender or replaying records. It cannot inspect another process's in-memory buffer.

Without `--test`, Doctor stays offline. Add `--test` to check connectivity and the project key. It sends one empty POST to `/api/records` with a deliberately invalid batch ID. The current receiver authenticates before returning HTTP 422 with `Invalid batch ID.` Only that response confirms the key. Redirects are never followed. An unrecognized response leaves authentication unverified.

No test event enters project statistics. `processing: unverified` means the check cannot confirm intake limits, queue processing, storage or dashboard visibility. If the key works, check the project and time range, delivery backlog and receiver workers.

`--report` and `--json` print JSON without the token, destination, local paths, response body or customer records. Redirect stdout to save it. A `problem_` entry exits with code 1. Warnings flag settings worth reviewing, including zero sampling.

## Release detection

Set `LARAOWL_RELEASE` to identify a deployment explicitly. Otherwise the SDK looks for an exact Git tag, CI build ID, commit SHA or application version. The SDK checks the main executable’s build information and the application checkout. For builds without this metadata, set `LARAOWL_COMMIT`, `LARAOWL_BRANCH` and `LARAOWL_REPOSITORY` alongside the release. The legacy `LARAOWL_DEPLOY` variable is also supported.

See the [Laravel setup example](examples/laravel/main.go). The root package exposes the client, request and monitoring APIs. The `laravel` package connects framework hooks. Delivery, telemetry, diagnostics and privacy helpers stay under `internal/`.

## Test this checkout

```sh
go vet -mod=readonly ./...
go test -mod=readonly -race ./...
```

These tests use synthetic data and local transports.

[Laravel Go setup guide](https://docs.laraowl.com/laravel-go) · [Delivery](https://docs.laraowl.com/delivery) · [Privacy](https://docs.laraowl.com/privacy)

## License

[MIT](LICENSE.md)

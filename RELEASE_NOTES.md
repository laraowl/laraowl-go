# LaraOwl Go SDK v0.2.0

The Go SDK recognizes additional public modules when a matching version and checksum are already in the local Go checksum database lookup cache. It makes no network requests. For minimal containers without this cache, approve extra modules with `LARAOWL_PUBLIC_PACKAGES`. Set `LARAOWL_DISCOVER_PACKAGES=false` to disable cache discovery. Runtime `GOPRIVATE` and `GONOSUMDB` patterns take precedence. Use `LARAOWL_EXCLUDE_PACKAGES` for comma-separated exact package names to omit, including built-in packages. Runtime and framework reporting are configured separately. Issue and notification thresholds are managed on the v1.5.0 receiver.

## What changed

- The Laravel Go integration observes sign-ins, rejected credentials, throttling, password resets and invalidated sessions. It recognizes typed authorization and rate-limit errors while preserving your existing responder. Use `Client.Security` for application-specific outcomes such as a confirmed MFA failure.
- The scheduler reads the Go runtime and selected linked modules from the running binary. It skips replacements, unversioned dependencies and modules outside the approved list. No module files are uploaded.
- Profile settings now control individual fields. Span attributes and custom properties receive additional filtering for verification codes, card security codes and ingestion keys. Cache and identity capture preferences are enforced.
- Module checksums have been refreshed.

You can control user ID, name, email, IP and security event collection separately. Optional response-header checks report exposure of the configured ingestion key without copying the matching header. Never put credentials, payment data or verification codes in custom events.

## Upgrade from v0.1.0

**Update the receiver first.** Use Community v1.5.0 or later with migrations applied, or confirm Cloud accepts both `security-event` and `inventory_v1`. Older receivers can reject mixed batches or treat inventory as a regular custom event. If the receiver must stay on an older version, set both flags in the monitored service before updating.

```dotenv
LARAOWL_CAPTURE_SECURITY_EVENTS=false
LARAOWL_DEPENDENCY_MONITORING=false
```

Use Go 1.27 or later. The adapter was tested with `go.laravel.com` v0.5.0.

```sh
go get github.com/laraowl/laraowl-go@v0.2.0
go mod tidy
go list -m github.com/laraowl/laraowl-go
go test ./...
```

Keep the current module path and review changes to `go.mod` and `go.sum`. Rebuild and restart application and scheduler processes. The Laravel Go adapter registers the hourly inventory task. For a standalone client, call `client.ReportDependencies()` from a periodic background task outside request handling.

## Verify the rollout

1. Review capture settings before enabling either feature. Security events and dependency monitoring default to enabled. Use `LARAOWL_CAPTURE_RUNTIME_VERSIONS=false` or `LARAOWL_CAPTURE_DEPENDENCIES=false` to narrow the inventory. `LARAOWL_INSTANCE_ID` is optional.
2. Deploy one instance and verify a normal request and its trace in LaraOwl. Once the receiver supports both features, remove any temporary disable flags and reload the configuration.
3. After the hourly inventory runs, check **Insights → Dependencies** for the correct service, environment, instance and versions. Check that excluded fields stay absent. An ordinary login can be recorded without opening an issue.
4. To roll back, disable the new reports before downgrading the receiver. Restore the previous application build and its locked dependencies, restart long-running processes and verify request delivery.

# Upgrading from v0.1.4 to v1.0.0

Marten keeps the module path `github.com/gomarten/marten` and the Go 1.22
minimum. Existing imports still work.

## Routing and middleware

Route middleware now belongs to the method that registers it. If two methods
need the same middleware, attach it to each route or put both routes in a
group that uses it.

Strict trailing-slash mode distinguishes `/items` from `/items/`. Check route
registrations if you previously depended on automatic normalization in strict
mode. Redirect mode still uses a 301 and now preserves the query string.

## Timeouts and body limits

Handlers should use the request context to stop ongoing work. When the
deadline expires, Marten sends a timeout response if the final HTTP status is
still pending. A response that already started keeps its status, and Marten
stops forwarding further writes.

Return a body-limit error from the handler to let `BodyLimit` write the 413.
A handler that writes its own response still controls the result.

## Proxies and static files

Call `app.SetTrustedProxies()` on direct deployments to ignore forwarding
headers. Behind a reverse proxy, pass the specific IP addresses or ranges of
the proxies you operate. Configure those proxies to append or replace
forwarding headers correctly. Without explicit configuration, Marten retains
the v0.1.4 forwarding-header behavior so existing applications can upgrade
without changing their client IPs unexpectedly.

Static prefixes match whole path segments. Go 1.24 and newer use a rooted
filesystem open. On Go 1.22 and 1.23, keep the static directory and its
contents under your control because path resolution and opening are separate
operations on those versions.

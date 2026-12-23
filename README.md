# Traefik Setup

Traefik v3 reverse proxy using Let's Encrypt TLS via Cloudflare DNS challenge.

## Resources

- [Changelog](CHANGELOG.md)
- [Contributing](CONTRIBUTING.md)
- [Security](SECURITY.md)

## Prerequisites

- Arch Linux host with `pacman`, `systemd`, and `firewalld`
- A Cloudflare account managing your domain's DNS
- A Cloudflare API token with **Zone → DNS → Edit** permission scoped to your domain

`traefik` and `cloudflared` are installed from Arch's official `extra` repository by `./update`
(`pacman -S --needed traefik cloudflared`); no manual package installation is required first.
Ongoing package updates are handled by whatever mechanism keeps this host's packages current
(e.g. an existing ansible-pull setup) - `./update` installs a pacman hook for each service so it
restarts automatically when its package is upgraded.

## First-time setup

### 1. Create the `.env` file

Copy the example and fill in your credentials:

```bash
cp .env.example .env
```

Edit `.env`:

```env
# Sources allowed to reach the admin-only routes: the Traefik dashboard, the logs
# UI and the VictoriaMetrics admin paths. Comma-separated CIDRs, no spaces.
# Here: the management, Main Wired, Main Wi-Fi and familiar subnets.
ADMIN_SOURCE_RANGES=192.168.27.0/24,192.168.28.0/24,192.168.80.0/24,192.168.190.0/24
CF_DNS_API_TOKEN=your_cloudflare_api_token
CLOUDFLARE_EMAIL=your@email.com
CLOUDFLARE_TUNNEL_TOKEN=your_cloudflare_tunnel_token
# Shared agent memory (credfeto-memory-docker): the SHA-256 of each space's
# bearer token (see "Bearer tokens"; never the token itself), and the wiki's
# htpasswd line (htpasswd -nbB mark '<password>'; single $ here, this file is not compose).
MEMORY_DEV_TOKEN_SHA256=your_memory_dev_token_sha256
MEMORY_NETADMIN_TOKEN_SHA256=your_memory_netadmin_token_sha256
MEMORY_WIKI_USERS=mark:$2y$05$replace_me
LAN_IPV6_PREFIX=2a02:8010:61d5::/48
```

`.env` is gitignored and will not be committed.

### Environment variables reference

| Variable | Required | Used by | Purpose |
| -------- | -------- | ------- | ------- |
| `ADMIN_SOURCE_RANGES` | Yes | `./update` | Comma-separated CIDRs (no spaces) for the `admin-only` middleware's `sourceRange`: the sources allowed to reach the Traefik dashboard, the logs UI and the VictoriaMetrics admin paths. On the proxies: the management, Main Wired, Main Wi-Fi and familiar subnets (`192.168.27.0/24,192.168.28.0/24,192.168.80.0/24,192.168.190.0/24`). `./update` stops before rendering any config if it is unset, empty or holds anything that is not an IP range. |
| `CLOUDFLARE_EMAIL` | Yes | `traefik` | Templated into `traefik.yml`'s `certificatesResolvers.letsencrypt.acme.email` for Let's Encrypt registration. |
| `CF_DNS_API_TOKEN` | Yes | `traefik` | Cloudflare DNS API token used by the ACME DNS challenge provider; read live from `.env` via `traefik.service`'s `EnvironmentFile=`. |
| `CLOUDFLARE_TUNNEL_TOKEN` | Yes | `cloudflared` | Used by `cloudflared service install` when `./update` first bootstraps the tunnel service, and written to `/etc/cloudflared/token` (root only) when that file is missing. |
| `MEMORY_DEV_TOKEN_SHA256` | Yes | `./update` | SHA-256 (64 lower-case hex characters) of the bearer token for the `memory.markridgwell.com/dev` space. Requests must include `Authorization: Bearer <token>`. See [Bearer tokens](#bearer-tokens). |
| `MEMORY_NETADMIN_TOKEN_SHA256` | Yes | `./update` | SHA-256 of the bearer token for the `memory.markridgwell.com/netadmin` space. Requests must include `Authorization: Bearer <token>`. See [Bearer tokens](#bearer-tokens). |
| `MEMORY_WIKI_USERS` | Yes | `./update` | Basic auth user for `wiki.markridgwell.com`. One `htpasswd -nbB mark '<password>'` line, with single `$` characters and no quotes; holds one user only. |
| `LAN_IPV6_PREFIX` | Yes | `./update` | The LAN's ISP-assigned global IPv6 prefix (e.g. `2a02:8010:61d5::/48`). `./update` uses it for both the firewall rules and the `internal-only` middleware's `sourceRange`, so a renumbering is a single edit followed by re-running `./update`. |
| `PROXY_FIREWALL_ENFORCE` | No | `firewall/configure` | Unset (the default) or anything other than `false` makes the egress firewall log and then drop anything it does not allow. `false` is observation mode (log only). See "Egress firewall". |
| `MCP_FUNFAIR_AUTH_TOKEN_SHA256` | No | `./update` | SHA-256 of the bearer token for `monitoring.markridgwell.com/mcp-funfair`, whose token is `MCP_FUNFAIR_AUTH_TOKEN` on the monitoring VM. Requests must include `Authorization: Bearer <token>`. Unset or empty, `./update` uses a random value, so the route stays closed. See [Bearer tokens](#bearer-tokens). |
| `MEMORY_DEV_TOKEN`, `MEMORY_NETADMIN_TOKEN`, `MCP_FUNFAIR_AUTH_TOKEN` | Must not be set | `./update` | The old plain-token variables. `./update` refuses to run while any of them is in `.env` or its environment. |

### Bearer tokens

The memory spaces (`/dev`, `/netadmin`) and the Funfair MCP (`/mcp-funfair`) take
`Authorization: Bearer <token>`. The proxy never holds those tokens: `.env` and the rendered
`dynamic_conf.yml` carry only each token's SHA-256, so reading the proxy's files, environment,
or the Traefik API/dashboard (which shows middleware configuration) gives nothing a client could
send.

The check is this repository's own Traefik plugin, `bearer-sha256` (`plugins/bearersha256`),
which `./update` installs under `/var/lib/traefik/plugins-local` and Traefik loads from source
(`experimental.localPlugins`), so nothing is downloaded. It hashes the presented token with
SHA-256 and compares the digest with the configured hash in constant time
(`crypto/subtle`). A missing, malformed or wrong token gets **403**; the right one is passed
through (the memory spaces drop the header first; the Funfair MCP keeps it, because its server
checks the token as well).

Why a plugin: the `traefik-api-token-middleware` plugin used before compares plain tokens with
`==` and has no hash option, and the one catalogue plugin with a SHA-256 option compares in
variable time, hashes the whole header value (`Bearer ...`) and prints its configuration at
start-up. A `forwardAuth` service would add a daemon, a unit and its sandbox for the same check,
and `basicAuth` would need the clients to change scheme.

To create or rotate a token, run `scripts/new-token` on your own machine (never on a proxy),
naming the route (`memory-dev`, `memory-netadmin` or `monitoring-funfair-mcp`):

```bash
scripts/new-token memory-dev
```

It makes a new random token (32 bytes as hex), prints it once, labelled as the value for the
client, and then prints the `.env` line holding only its SHA-256 (hashed without a trailing
newline, as the plugin does), for example `MEMORY_DEV_TOKEN_SHA256=<hash>`. It writes nothing to
disk and uses no network; any other route name is refused with the list of valid ones.

1. Paste the `.env` line into `.env` on each proxy, replacing the old one, then run `./update`.
2. Give the token itself only to the client (for the Funfair MCP, also to the monitoring VM's
   `MCP_FUNFAIR_AUTH_TOKEN`).

`./update` refuses to run while a plain-token variable (`MEMORY_DEV_TOKEN`,
`MEMORY_NETADMIN_TOKEN`, `MCP_FUNFAIR_AUTH_TOKEN`) is still set, checks that each hash is 64
lower-case hex characters (and not the hash of an empty string), and never prints the values.
`plugins/check-bearer-sha256` runs the plugin's Go tests, checks that a rendered
`dynamic_conf.yml` holds the hash and not the token, and checks that `scripts/new-token` prints
a `.env` line `./update` accepts; the `Repo: Test bearer-sha256 plugin`
workflow runs it.

### 2. Start Traefik

```bash
./update
```

The `update` script validates `.env`, installs/updates the `traefik` and `cloudflared` packages,
installs pacman hooks that restart each service on its own package upgrade, generates
`traefik.yml` and `dynamic_conf.yml` from their templates, sets up ACME storage and firewall
rules, bootstraps the cloudflared tunnel service on first run, leaves the proxy a single static
IPv6 address (see [IPv6 source address](#ipv6-source-address)), and enables/starts both
services.

## Service sandbox

`./update` installs a systemd drop-in for each service from this repository,
`systemd/traefik.service.d/hardening.conf` and `systemd/cloudflared.service.d/hardening.conf`,
into `/etc/systemd/system/<unit>.d/`. It restarts a service only when its config or drop-in
changed. Each needed restart is recorded in `/var/lib/credfeto-traefik/restart-pending-<unit>`
first, so a run that fails part-way, or a restart that fails, leaves it pending for the next
run; one service failing to restart does not stop the other from restarting.

- `traefik` keeps the packaged unit's `User=traefik`, `ProtectSystem=strict` and `ReadWritePaths`,
  and gains `NoNewPrivileges`, a capability set of `CAP_NET_BIND_SERVICE` only, kernel, clock,
  hostname and device protections, a `@system-service` system call filter and `UMask=0077`.
- `cloudflared` runs as a dynamic user with no capabilities and the same protections. The
  tunnel token stays in the root-only `/etc/cloudflared/token` (`./update` writes it from
  `CLOUDFLARE_TUNNEL_TOKEN` when it is missing); systemd passes it in as a credential
  (`LoadCredential=token:`), and the drop-in replaces `ExecStart` to read it from there.

Exposure scores from `systemd-analyze security --offline=true` on the merged units:

| Unit | Before | After |
| --- | --- | --- |
| `traefik.service` | 7.6 EXPOSED | 1.5 OK |
| `cloudflared.service` | 9.4 UNSAFE | 1.3 OK |

Check the live result with `systemd-analyze security traefik.service cloudflared.service`, and
look for denials with `journalctl -u traefik -u cloudflared -b`. If a plugin fails under
`MemoryDenyWriteExecute`, remove that line from the traefik drop-in and re-run `./update`.

## IPv6 source address

The baseline's `eth0.network` turns on IPv6 privacy extensions and sets `Token=prefixstable`, so
besides its static address the proxy had a stable SLAAC address and a rotating temporary one, and
connections it starts could leave from either. The DNS servers only accept the proxies' static
addresses (`2a02:8010:61d5:140::250` and `::251`), so traefik's IPv6 health checks to them failed
with `permission denied`. A source route for `LAN_IPV6_PREFIX` (#100) did not fix it: the kernel's
per-CPU route cache still picked the source at random (#102). So each proxy now has a single global
IPv6 address, its static one, and there is nothing else to pick.

`./update` finds the static global IPv6 address on the main interface (the first `eth*`, `enp*`
or `ens*` link) inside `LAN_IPV6_PREFIX`, ignoring dynamic, temporary and deprecated addresses,
and fails if there is more than one. Once the token below is in place, SLAAC owns that address
and it shows as `dynamic mngtmpaddr`; `./update` then accepts the one such address whose interface
ID equals the configured `Token=static:`, and fails if there is none, or no token configured. It
installs `/etc/systemd/network/<network file>.network.d/credfeto-traefik-ipv6-source.conf`
(0644) beside the `.network` file networkd uses for that interface (`eth0.network` from the
baseline), with the static address's interface ID as the token (`::250` on proxy-01, `::251` on
proxy-02):

```ini
[Network]
IPv6PrivacyExtensions=no

[IPv6AcceptRA]
Token=
Token=static:::250
```

`Token=` lines add up, so the empty `Token=` clears the baseline's `Token=prefixstable`; without
it the stable SLAAC address stays. Router advertisements still give the default route. The same
file used to hold the #100 source route, so rewriting it removes that route; `./update` also
deletes the hand-made test drop-in `zz-token-test.conf` in the same directory.

Only when the drop-in changed (or the test drop-in was removed), `./update` runs `networkctl
reload` and `networkctl reconfigure <interface>`, then waits up to 30 seconds for the IPv6
default route to come back. **The reconfigure drops IPv6 on the interface for a few seconds, and
the stable and temporary addresses go for good:** run `./update` over IPv4 or the static address,
and on one proxy at a time. On every run it then removes any runtime route for exactly
`LAN_IPV6_PREFIX` on that interface that networkd does not manage (`proto boot`, which is what a
hand-added `ip -6 route add` makes; the connected `/64` is `proto kernel` and is not touched),
and flushes the IPv6 route cache if it changed anything. Finally it checks, for up to 30 seconds,
that the static address is the only global IPv6 address inside `LAN_IPV6_PREFIX` on the
interface, and that `ip -6 route get` shows it as `src` in all 18 lookups (three for each DNS
server, `2a02:8010:61d5:42::101` to `::106`); otherwise it fails. To check by hand:
`ip -6 addr show scope global` lists only `::250` (or `::251`).

## Configuration files

| File | Purpose |
| ---- | ------- |
| `traefik.template.yml` | Static configuration template: entrypoints, ACME, providers; committed to git |
| `dynamic_conf.template.yml` | Dynamic configuration template: routers, services, middlewares; committed to git |
| `/etc/traefik/traefik.yml` | Generated from `traefik.template.yml` by `./update`; deployed on the host, never committed |
| `/etc/traefik/dynamic_conf.yml` | Generated from `dynamic_conf.template.yml` by `./update`; deployed on the host, never committed |
| `/etc/traefik/acme.json` | Let's Encrypt certificate storage |
| `plugins/bearersha256/` | The `bearer-sha256` Traefik plugin (bearer token SHA-256 check); `./update` installs it to `/var/lib/traefik/plugins-local/src/<moduleName>` |
| `scripts/new-token` | Makes a new bearer token for a route and prints it with the `.env` line holding its SHA-256 (see [Bearer tokens](#bearer-tokens)); run on your own machine, never on a proxy |

## Adding a new service

In `dynamic_conf.template.yml`, add a router and service following the existing pattern. Traefik forwards the original `Host` header by default, so add a header middleware only when the backend expects a different `Host` (as `my-service.local` does here):

```yaml
http:
  routers:
    my-router:
      rule: "Host(`my-service.markridgwell.com`)"
      service: my-service
      entryPoints:
        - web-general
      middlewares:
        - my-header

  services:
    my-service:
      loadBalancer:
        servers:
          - url: "https://192.168.10.10:5555"
          - url: "https://192.168.10.20:5555"

  middlewares:
    my-header:
      headers:
        customRequestHeaders:
          Host: "my-service.local"
```

The `markridgwell.com` / `*.markridgwell.com` wildcard certificate is declared once, under `entryPoints.web-general.http.tls` in `traefik.template.yml`, so every router on the `web-general` entrypoint shares it. New `web-general` routers therefore need no `tls` block. For a service that should only be reachable from the LAN, also add the existing `internal-only` middleware to the router's `middlewares` list.

The `internal-only` middleware is an `ipAllowList` that admits the private IPv4 ranges, IPv6 unique local and link-local addresses, and the LAN's global IPv6 prefix. It checks the TCP remote address of the connection, not `X-Forwarded-For`. Loopback is deliberately excluded: `cloudflared` connects to Traefik over loopback, so excluding it means requests arriving through Cloudflare Tunnel are refused with `403 Forbidden` on these hosts.

For a service that only administrators should reach (no authentication of its own and dangerous to expose to IoT, Guest or Media devices), use the `admin-only` middleware instead. It is an `ipAllowList` whose `sourceRange` is `ADMIN_SOURCE_RANGES` from `.env`, and it also checks the TCP remote address. It carries the Traefik dashboard, the logs UI and the VictoriaMetrics admin paths.

Traefik watches `dynamic_conf.yml` for changes and reloads automatically; no restart required for route or service changes. To apply template changes that alter substituted values such as the memory token hashes, re-run `./update`.

## DNS services

The following DNS routes are configured in `dynamic_conf.template.yml`. Every `dns*.markridgwell.com` router, both the `-v6` and the plain router, carries the `internal-only` middleware, so these hosts are not reachable through Cloudflare Tunnel:

| Hostname | IPv4 upstream target | IPv6 upstream target |
| -------- | --------------------- | --------------------- |
| `dns.markridgwell.com` | `https://192.168.42.101`, `.102`, `.103`, `.104`, `.105`, `.106` | `https://[2a02:8010:61d5:42::101]`, `::102`, `::103`, `::104`, `::105`, `::106` |
| `dns-01.markridgwell.com` | `https://192.168.42.101:53443` | `https://[2a02:8010:61d5:42::101]:53443` |
| `dns-02.markridgwell.com` | `https://192.168.42.102:53443` | `https://[2a02:8010:61d5:42::102]:53443` |
| `dns-03.markridgwell.com` | `https://192.168.42.103:53443` | `https://[2a02:8010:61d5:42::103]:53443` |
| `dns-04.markridgwell.com` | `https://192.168.42.104:53443` | `https://[2a02:8010:61d5:42::104]:53443` |
| `dns-05.markridgwell.com` | `https://192.168.42.105:53443` | `https://[2a02:8010:61d5:42::105]:53443` |
| `dns-06.markridgwell.com` | `https://192.168.42.106:53443` | `https://[2a02:8010:61d5:42::106]:53443` |

### TLS and Host behaviour for `dns.markridgwell.com`

- Upstream TLS uses a dedicated `serversTransports.dns` transport.
- `insecureSkipVerify: true` is enabled to allow self-signed backend certificates.
- `serverName: "dns.markridgwell.com"` is set so SNI matches the backend certificate name.
- The original `Host: dns.markridgwell.com` header is forwarded unchanged, because Traefik's default `passHostHeader: true` applies.

The `dns-01` to `dns-06` routes forward to HTTPS backends on port `53443` via the shared `serversTransports.dns-admin` transport, and forward the original `Host` header unchanged.

### IPv6-aware routing

Each `dns*.markridgwell.com` host has two routers: a `-v6` router matching `ClientIP(`::/0`)` at `priority: 100`, and the plain `Host()` router at `priority: 1` as the fallback. A request arriving over IPv6 matches the `-v6` router and is forwarded to the `-v6` service (the IPv6 backend addresses above); everything else (IPv4 clients, or any host without a `-v6` router defined) falls through to the plain router and IPv4 backend. This requires the client's real IP to reach Traefik unmodified; it relies on `forwardedHeaders.trustedIPs` in `traefik.yml` being scoped to private ranges only, so a public client's `ClientIP()` reflects their actual connection rather than a spoofable header.

## Egress firewall

`./update` (step 8c) runs `firewall/configure`, which locks the proxy's outbound traffic down with one nftables table, `inet prx_egress`, built and loaded by `firewall/egress`. Inbound is already covered by step 8: Traefik runs on the host, so the public zone's rules filter it directly.

What the proxy may connect to:

- every backend in the rendered `/etc/traefik/dynamic_conf.yml` (each `url:` host and port, plus TCP service `address:` entries), so a new route works as soon as `./update` renders it
- DNS to the fleet's DNS servers, NTP to the router, journald uploads to monitoring, ICMP
- the Cloudflare tunnel (cloudflared, 7844 tcp/udp) and the Cloudflare API (ACME DNS challenge), Let's Encrypt, the Traefik plugin catalogue, GitHub, and the Arch package sources (the pacman mirrors in `/etc/pacman.d/mirrorlist`, chaotic-aur, pkgstats, the Arch WKD)

`proxy-egress-refresh.timer` rebuilds the table 30 seconds after boot and then every 10 minutes: it re-reads the backends from `/etc/traefik/dynamic_conf.yml` and the mirrors from `/etc/pacman.d/mirrorlist`, resolves the names without a stable address (a name that does not resolve keeps its last good addresses), reads GitHub's and Cloudflare's published ranges (`firewall/github-egress-ranges` and `firewall/cloudflare-egress-ranges`), and only loads the table when it differs from the loaded one. The whole table, address sets included, is replaced in a single `nft -f` transaction: a refresh never makes firewalld reload, and a ruleset that fails to load leaves the previous one in place. firewalld keeps the host's base zones and never sees this table. `proxy-firewall-sync.timer` (every 15 minutes) pulls the checkout and re-runs `firewall/configure` when anything under `firewall/` changed since the commit it last applied; route changes still need `./update`. The `Repo: Update egress ranges` workflow regenerates the two range files daily and commits any change to main, refusing a list that has shrunk by more than a fifth.

`PROXY_FIREWALL_ENFORCE` in `.env` is the only switch. Unset (the default) or anything other than `false` enforces: traffic that matches none of the rules is logged with the prefix `prx-egress-unmatched:` (rate-limited to 30 a minute) and then dropped, so blocked attempts stay visible:

```sh
sudo journalctl -k --since -1d | grep prx-egress-unmatched
```

`PROXY_FIREWALL_ENFORCE=false` is the opt-out: every rule is in place, but unmatched traffic still flows and is only logged. Use it to observe a new host, or to lift the block while a missing destination is added; run `./update` (or `firewall/configure`) after changing it. GitHub and the pacman mirrors stay allowed in both modes, so a fix can always be pulled. To see the live egress rules:

```sh
sudo nft list table inet prx_egress
```

## Dashboard

The Traefik dashboard is available at `https://proxy.markridgwell.com` once running (admin sources only via the `admin-only` middleware, `ADMIN_SOURCE_RANGES`; not reachable through Cloudflare Tunnel). It has no authentication of its own. `api.debug` is off, so the debug endpoints are not served.

## Services

All services are accessible via HTTPS on port 443 with Let's Encrypt certificates unless stated otherwise.

### Development Cache Services

### Docker Services

- `docker-cache.markridgwell.com` → `http://192.168.33.202:8081` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)

### Git / Workflow Services

- `github-api.markridgwell.com` → `http://192.168.39.11:3000` and `http://192.168.39.12:3000` (git-01, git-02) (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `git-workflow.markridgwell.com` → `https://192.168.38.10:8081` (dispatcher) (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `workflow-mcp.markridgwell.com` → `https://192.168.39.11:8091` and `https://192.168.39.12:8091` (git-01, git-02) (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)

### Key Management

- `keys.markridgwell.com` → `https://192.168.29.220:8081` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)

### Monitoring

- `monitoring.markridgwell.com` → `http://192.168.160.134:8428`, also available on port **457** (HTTP direct, POST to the ingest paths only; see below)
- `monitoring.markridgwell.com/api/v1/admin`, `/snapshot`, `/internal` and `/debug` → `http://192.168.160.134:8428` (VictoriaMetrics admin paths: series deletes, snapshots, internals, pprof; admin sources only via the `admin-only` middleware, `monitoring-admin-router`)
- `logs.markridgwell.com` → `http://192.168.160.134:9428` (VictoriaLogs UI and API, no authentication; admin sources only via the `admin-only` middleware; not reachable through Cloudflare Tunnel)
- `logs.markridgwell.com/mcp` → `http://192.168.160.134:8083` (VictoriaLogs MCP server, no authentication; internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `monitoring.markridgwell.com/mcp-funfair` → `http://192.168.160.134:8084` (restricted Funfair MCP server; reachable from outside, also on port **457** via Cloudflare Tunnel; bearer token required, see below)

#### Monitoring: write-only direct port (457)

Port 457 is the Cloudflare Tunnel origin for `monitoring.markridgwell.com`, intended for remote Telegraf agents and Home Assistant to push metrics into VictoriaMetrics, which has no built-in authentication. The router on port 457 only matches `POST` requests to the ingest paths: `/write`, `/api/v2/write`, `/api/v1/write`, `/influx/...` and `/query` (Home Assistant's InfluxDB v1 integration sends `SHOW DATABASES` there). Any other method or path (label and series reads, `/api/v1/import`, `/api/v1/export`, admin deletes) matches no route and gets 404. On `:443` the main route is open to any source (writes and queries, so Home Assistant and Telegraf on the LAN keep working), except the VictoriaMetrics admin paths (`/api/v1/admin`, `/snapshot`, `/internal`, `/debug`): a higher-priority router sends those to the same backend through the `admin-only` middleware, so any other source gets `403 Forbidden`.

#### Monitoring: restricted MCP for the Funfair fleets

`monitoring.markridgwell.com/mcp-funfair` forwards to the restricted Funfair MCP server on the monitoring VM (`http://192.168.160.134:8084`). It is reachable from outside: its router listens on `web-general` and on port 457, and takes any method, so it is the one exception to the ingest-only rule above. A request without the token never reaches the MCP server:

- The `bearer-sha256` plugin (see [Bearer tokens](#bearer-tokens)) hashes the token in `Authorization: Bearer <token>`, compares it with `MCP_FUNFAIR_AUTH_TOKEN_SHA256`, and answers 403 when it does not match. Unlike the memory spaces, it keeps the header on success, because the MCP server checks the same token (`MCP_FUNFAIR_AUTH_TOKEN` on the monitoring VM).
- Traefik then rewrites the path to `/mcp` before forwarding the request.
- With `MCP_FUNFAIR_AUTH_TOKEN_SHA256` unset, `./update` uses a random hash that no known token matches, so the route stays closed.

### Home Automation

- `homeassistant.markridgwell.com` → `http://192.168.35.8:8123` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `audiobookshelf.markridgwell.com` → `http://192.168.31.16:13378` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `librisync.markridgwell.com` → `http://192.168.31.16:8383` (LibriSync Server web UI and API; internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `familiar.markridgwell.com` → `http://192.168.190.129:8081` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `edge-familiar.markridgwell.com` → `http://192.168.190.129:8083` (Familiar inbound webhooks, the edge listener; internal only via the `internal-only` middleware)
- `trmnl.markridgwell.com` → `http://192.168.30.31:8080` (TRMNL server, internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `trmnl-assets.markridgwell.com` → `http://192.168.30.31:8081` (local TRMNL framework assets, internal only)
- `defi.markridgwell.com` → `https://192.168.150.12`, also available on port **447** (HTTP direct)
- `cctv.markridgwell.com` → `https://192.168.60.180` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)

### Media

- `photos.markridgwell.com` → `http://192.168.31.154:2283` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)

### Finance

- `rotki.markridgwell.com` → `http://192.168.230.10:8084` (rotki; internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)

### NuGet Registries

- `api-nuget.markridgwell.com` → `https://192.168.200.100:5555`, `https://192.168.200.101:5555`, also available on port **449** (HTTP direct)
- `funfair-nuget.markridgwell.com` → `https://192.168.200.100:5555`, `https://192.168.200.101:5555`, also available on port **455** (HTTP direct)
- `funfair-prerelease-nuget.markridgwell.com` → `https://192.168.200.100:5555`, `https://192.168.200.101:5555`, also available on port **456** (HTTP direct)

### NPM Registry

- `npm.markridgwell.com` → `https://192.168.200.100:5555`, `https://192.168.200.101:5555`, also available on port **448** (HTTP direct)

### .NET Build Artefacts

- `dotnet.markridgwell.com` → `https://192.168.200.100:5555`, `https://192.168.200.101:5555` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)

### AI Services

- `ollama.markridgwell.com` → `https://192.168.150.10:5555`, `https://192.168.150.20:5555` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `memory.markridgwell.com/dev` → `http://192.168.36.30:8101` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel; bearer token required)
- `memory.markridgwell.com/netadmin` → `http://192.168.36.30:8102` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel; bearer token required)
- `wiki.markridgwell.com` → `http://192.168.36.30:8103` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel; basic auth required)

#### AI Memory: per-space bearer tokens and wiki basic auth

Each memory space on `memory.markridgwell.com` has its own path prefix and its own bearer token:

- Traefik strips the path prefix (`/dev` or `/netadmin`) before forwarding the request to the space's backend.
- The `bearer-sha256` plugin (see [Bearer tokens](#bearer-tokens)) hashes the token in `Authorization: Bearer <token>` and compares it with that space's hash (`MEMORY_DEV_TOKEN_SHA256` or `MEMORY_NETADMIN_TOKEN_SHA256`). It answers 403 when it does not match, and removes the header before forwarding when it does.
- `internal-only` runs first, so a request from outside the LAN gets 403 whatever its token.

`wiki.markridgwell.com` uses Traefik basic auth with the single user in `MEMORY_WIKI_USERS`.

### Linux Package Mirrors

- `aur-repo.markridgwell.com` → `https://192.168.150.10:5555`, `https://192.168.150.20:5555` (internal only via the `internal-only` middleware; not reachable through Cloudflare Tunnel)
- `pacman.markridgwell.com` → `https://192.168.210.200:7777`, `https://192.168.210.201:7777`, also available on port **452** (HTTP direct)
- `flathub.markridgwell.com` → `https://192.168.210.200:7777`, `https://192.168.210.201:7777`, also available on port **453** (HTTP direct)

## Port Mappings

The following table lists all exposed ports and their purposes:

- **80** (TCP): HTTP entrypoint; redirects every request to the 443 entrypoint over HTTPS
- **443** (TCP/UDP): HTTPS entrypoint; all services with Let's Encrypt TLS + HTTP/3

All HTTPS responses on port 443 carry a `Strict-Transport-Security` header
(`max-age=63072000; includeSubDomains; preload`, i.e. 2 years).

The ports below are plain HTTP used as Cloudflare Tunnel origin services.
**Each hostname must have its own dedicated port**: Cloudflare Tunnel ingress rules
route by hostname, and each rule maps to a single origin URL (including port).

- **853** (TCP): DNS-over-TLS for `dns.markridgwell.com` (LAN/Tailscale only). TLS is terminated by Traefik and forwarded to the Technitium DNS-over-TCP-PROXY port 538 with PROXY protocol v2.
- **447** (TCP): DeFi Service, HTTP (Cloudflare Tunnel origin)
- **448** (TCP): NPM Registry, HTTP (Cloudflare Tunnel origin)
- **449** (TCP): API NuGet Registry, HTTP (Cloudflare Tunnel origin)
- **452** (TCP): Pacman Cache, HTTP (Cloudflare Tunnel origin)
- **453** (TCP): Flathub Repository, HTTP (Cloudflare Tunnel origin)
- **455** (TCP): FunFair NuGet Registry, HTTP (Cloudflare Tunnel origin)
- **456** (TCP): FunFair Pre-release NuGet Registry, HTTP (Cloudflare Tunnel origin)
- **457** (TCP): Monitoring, HTTP (Cloudflare Tunnel origin)

TLS is terminated by Cloudflare on the public side. Traefik does not re-encrypt
the internal leg from `cloudflared` to itself.

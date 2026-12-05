# Compose deployment (full-featured example)

A copy-and-run, single-node Miabi stack that turns on the optional pieces most
self-hosters want, so you can see the knobs in one place:

- **Reverse-proxy gateway** (Goma) — terminates TLS, auto-issues Let's Encrypt
  certs, and serves the per-app route files Miabi writes.
- **Built-in container registry** — enabled, so git-source app deploys and
  pipeline builds work (a runner builds the image and pushes it here).
- **One-click public app URLs** — a wildcard base domain (`*.apps.example.com`).
- **Externalized log store** — deploy/pipeline/job/backup logs on a shared volume.
- **Scale-out worker** — a commented `miabi-worker` service showing how to move
  the background worker out of the panel process (and the shared-log-volume rule).

> This is the **only** Compose stack Miabi ships — there is no second, minimal copy
> in `deploy/` to drift out of sync with it. Everything lives in one folder you can
> copy anywhere. Turn the optional pieces off by leaving their `.env` keys unset.
>
> For a **managed** install, don't use Compose at all: `deploy/install.sh` (or
> `docker run … install`) has Miabi create and own the stack itself, which is what
> makes `miabi update` able to replace the control plane. See the
> [installation docs](https://miabi.io/docs/getting-started/installation).

## Layout

```
examples/compose/
├── compose.yaml           # default: postgres · redis · Goma gateway · miabi (+ optional worker)
├── compose.traefik.yaml   # variant: same stack with Traefik as the edge proxy instead of Goma
├── goma.yml               # Goma config (TLS/ACME, panel route, per-app providers)
└── .env.example           # the complete configuration — domains, secrets, toggles
```

Both stacks read a single `.env`, and **that file is the only place anything is
configured**. Neither compose file declares an environment of its own; each hands
`.env` straight to the container. So you **copy `.env.example` → `.env`, fill in
the values, and deploy** — there is nothing to edit in the YAML. (Goma expands
`${MIABI_DOMAIN}` & friends from the same env at load time.)

`.env.example` is the full reference — every setting Miabi accepts, with the
values this stack needs already filled in. The keys marked **REQUIRED** are the
ones you must supply.

## Run it

```sh
cp .env.example .env
# Edit .env: MIABI_DOMAIN, MIABI_WEB_URL, MIABI_EXTERNAL_BASE_DOMAIN, and secrets.
openssl rand -hex 32          # use for MIABI_JWT_SECRET and MIABI_ENCRYPTION_KEY
echo "DOCKER_GID=$(stat -c '%g' /var/run/docker.sock)" >> .env

# Optional but recommended on a busy multi-tenant host: pre-create the shared
# `miabi-proxy` bridge with a roomy CIDR so it isn't capped by Docker's small default
# pool. (Compose here creates it for you otherwise; the production deploy/ stack
# and install.sh always pre-create it as an external network.)
docker network create --driver bridge --subnet 10.63.0.0/16 miabi-proxy || true

docker compose up -d
```

### Two networks

The stack comes up on **two** Docker networks, and this is load-bearing:

| Network | Who is on it |
|---|---|
| `miabi-proxy` | the gateway, and every app container Miabi exposes with a route |
| `miabi-internal` | PostgreSQL, Redis, the control plane — and the gateway |

Everything on a Docker network can resolve and dial everything else on it by name.
The control-plane database has a **single superuser password** covering every
workspace and every stored secret, and Redis holds the background job queue — so
an application being compromised must not put them one DNS lookup away. The
gateway is the only service on both, which is what keeps `miabi-proxy` ingress-only:
traffic crosses into the platform at a proxy that terminates TLS and applies your
[routes and middlewares](https://miabi.io/docs/networking/routing-and-middlewares),
not at a flat bridge.

Nothing about deploying or exposing apps changes — your containers still join
`miabi-proxy` when they have a route.

**Upgrading a stack that predates this?** Add `MIABI_INTERNAL_NETWORK=miabi-internal`
to your `.env` before `docker compose up -d`. Miabi reads it to place the helper
containers it runs out of process (platform backups, the built-in registry); left
empty, those stay on the proxy network alone — where the database no longer is, and where the
registry would be reachable by every app container. Compose recreates the containers
onto their new networks for you.

**Created before miabi-proxy?** The shared network used to be `miabi`, and your
routed apps are attached to it. Keep `MIABI_PROXY_NETWORK=miabi` in your `.env`, and
add a `compose.override.yaml` next to `compose.yaml` that adopts the existing network
(compose otherwise refuses it, since it was created under the old key):

```yaml
networks:
  miabi-proxy:
    name: miabi
    external: true
```

### Prefer Traefik as the edge proxy?

```sh
docker compose -f compose.traefik.yaml up -d
```

Traefik terminates TLS and routes by Docker labels. Note the trade-offs: app
routes are exposed via `traefik.*` labels you add per app (App → Settings →
Container labels), and rolling/canary deploys, the **built-in registry**
(leave `MIABI_REGISTRY_HOST` empty) and **Workspace Analytics**
(`MIABI_ANALYTICS_ENABLED=false`) all **require Goma**. Analytics in particular
is not degraded but absent: the dashboards roll up an event stream only Goma
publishes, and requests never reach the control plane, so there is nothing else
to count. Details are in the header of
[`compose.traefik.yaml`](./compose.traefik.yaml).

Comparing on speed? See the
[Goma Gateway vs Traefik benchmark](https://github.com/jkaninda/goma-gateway-vs-traefik):
neither wins across the board (Traefik leads at moderate concurrency, Goma at high
concurrency), and Goma uses 3–4× less memory. The
[Goma Gateway benchmark](https://github.com/jkaninda/goma-gateway-benchmark) adds route
changes and backend failover: with one of four backends down, 0.05% of requests fail on
Goma against 17% on Traefik.

**DNS:** point both records at this host so Goma can issue certs and serve
one-click URLs:

| Record | Points to |
|---|---|
| `miabi.example.com` (panel) | this host |
| `*.apps.example.com` (apps) | this host |

Then open `https://miabi.example.com` and log in with `MIABI_ADMIN_EMAIL` /
`MIABI_ADMIN_PASSWORD`.

## Next steps

- **Add a runner** (required for git builds): Settings → Runners shows the
  `docker run … miabi/runner` command. Runners dial out to the panel, so they can
  run on this host or anywhere else.
- **Scale the worker:** uncomment the `miabi-worker` service in `compose.yaml`.
  It must mount the same `miabi-logs` volume so the panel can read the logs it
  externalizes.
- Every setting lives in [`.env.example`](./.env.example); the repo-root
  [`.env.example`](../../.env.example) is the same reference for non-Compose installs.

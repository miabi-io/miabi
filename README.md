<p align="center">
  <img src="https://raw.githubusercontent.com/miabi-io/miabi/main/logo.png" alt="Miabi" width="140" />
</p>

<h1 align="center">Miabi</h1>

<p align="center">
  <strong>The open-source platform for building and operating your own cloud.</strong><br/>
  Run your infrastructure across multiple locations, regions, and providers from a single platform.
</p>

<p align="center">
  <a href="#quick-start">Quick Start</a> ·
  <a href="#who-its-for">Who it's for</a> ·
  <a href="#live-demo">Live Demo</a> ·
  <a href="#where-it-runs">Topologies</a> ·
  <a href="#features">Features</a> ·
  <a href="#how-miabi-compares">Comparison</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="https://docs.miabi.io">Docs</a> ·
  <a href="https://github.com/miabi-io/examples">Examples</a>
</p>

<p align="center">
  <a href="https://github.com/miabi-io/miabi/actions/workflows/ci.yml"><img src="https://github.com/miabi-io/miabi/actions/workflows/ci.yml/badge.svg" alt="CI" /></a>
  <a href="https://go.dev/"><img src="https://img.shields.io/github/go-mod/go-version/miabi-io/miabi" alt="Go version"/></a>
  <a href="https://github.com/miabi-io/miabi/releases"><img src="https://img.shields.io/github/v/release/miabi-io/miabi" alt="Release" /></a>
  <a href="https://hub.docker.com/r/miabi/miabi"><img src="https://img.shields.io/docker/pulls/miabi/miabi" alt="Docker Pulls" /></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/miabi-io/miabi" alt="License" /></a>
  <a href="https://pkg.go.dev/github.com/miabi-io/miabi"><img src="https://pkg.go.dev/badge/github.com/miabi-io/miabi.svg" alt="Go Reference" /></a>
</p>

<p align="center">
  <img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/dashboard.png" alt="Miabi dashboard" width="900"/>
</p>

---

**Miabi** turns servers you already have into a cloud you own. Bring machines from any provider, any datacenter, an office, or a homelab, and Miabi gives you one control plane over all of them: applications, managed databases, storage, networking, TLS, a container registry, CI/CD, identity, quotas, monitoring, and analytics.

Each site becomes a **location**. Your users pick one when they create a workspace, the same way they would pick a region on a public cloud, and their apps and data run there, served through that location's own gateway. Start with a single server; add nodes, clusters, and regions later without a reinstall.

Everything stays on your infrastructure: the control plane, the data, and the runtime are yours to own, move, and inspect. There is no managed service in the middle and no vendor to leave.

```
                        One Miabi control plane
              console · CLI · REST API · Terraform · GitOps
                                 │
        ┌────────────────────────┼────────────────────────┐
        ▼                        ▼                        ▼
  Location: Paris         Location: Frankfurt       Location: Office
  provider A              provider B                on-prem, behind NAT
  cluster + gateway       cluster + gateway         single node + gateway
```

> **What Miabi is not.** Miabi does not rent or provision machines. You bring the servers; Miabi is the cloud layer that runs on top of them, on plain Docker.

> **The name.** *Miabi* is Tshiluba (Kasai, DR Congo 🇨🇩) for the **muabi trees**, traditionally associated with blessing and growth. It joins the same family as its siblings [Goma Gateway](https://github.com/jkaninda/goma-gateway) and [Posta](https://github.com/goposta/posta).

## Contents

- [Who it's for](#who-its-for)
- [Quick Start](#quick-start)
- [Why Miabi](#why-miabi)
- [Your cloud, service by service](#your-cloud-service-by-service)
- [Where it runs](#where-it-runs)
- [Features](#features)
- [Screenshots](#screenshots)
- [How Miabi compares](#how-miabi-compares)
- [Architecture](#architecture)
- [Live Demo](#live-demo)
- [Development](#development)
- [Ecosystem](#ecosystem)
- [Support & contributing](#support--contributing)
- [License](#license)

---

## Who it's for

The same platform serves each of these, on one VPS or across several regions.

| You are | The cloud you build | Guide |
| --- | --- | --- |
| A solo developer or homelabber | A personal cloud for your own apps, on your own server, VPS, or homelab | [One server](https://docs.miabi.io/docs/use-cases/single-node) · [Homelab](https://docs.miabi.io/docs/use-cases/homelab) |
| A startup or company | A private cloud for your teams, with GitOps, SSO, and production kept apart from staging | [Teams and companies](https://docs.miabi.io/docs/use-cases/teams) |
| A hosting provider, MSP, or agency | A public cloud of your own: customer workspaces, plans sold as products, and a choice of locations; white-label branding and premium tiers come with a Service Provider license | [Hosting providers and agencies](https://docs.miabi.io/docs/use-cases/hosting-providers) |
| A group serving several organizations (Enterprise) | A shared cloud where each organization has its own users, sign-in, and optionally its own dedicated servers | [Several organizations](https://docs.miabi.io/docs/use-cases/multiple-organizations) |
| A university or training provider | A campus cloud: a workspace per student or course, university sign-in, and plans that keep a class within the hardware you have | [Universities and training](https://docs.miabi.io/docs/use-cases/education) |

See **[all use cases](https://docs.miabi.io/docs/use-cases/overview/)**.

---

## Quick Start

Your cloud starts with one server.

**Requirements:** a Linux host with a reachable Docker socket, a domain pointing at it, and ports 80/443 free. 2 vCPU and 2 GB run the platform itself; size up for your apps and databases. PostgreSQL and Redis are brought up as part of the stack.

```bash
curl -fsSL https://get.miabi.io | sudo MIABI_DOMAIN=miabi.example.com \
  MIABI_ADMIN_EMAIL=you@example.com bash
```

The script installs Docker if missing, installs the `miabi` CLI, brings up the stack, and prints the admin password. From there:

```bash
sudo miabi system status
sudo miabi system restart
sudo miabi upgrade
sudo miabi system uninstall
```

<details>
<summary><strong>Other install paths</strong> — CLI, no root, Docker Compose</summary>

<br/>

Install the [CLI](https://github.com/miabi-io/cli/releases) and run the same converge yourself:

```bash
sudo miabi setup --domain miabi.example.com --admin-email you@example.com
```

Or use no binary at all. The Miabi image is an installer too, which is the path to take when you **don't have root**:

```bash
docker run --rm -it \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v /etc/miabi:/etc/miabi \
  miabi/miabi:latest install --domain miabi.example.com --admin-email you@example.com
```

`install`, `upgrade`, `restart`, `status`, and `uninstall` on the image are the same commands as `miabi setup` / `miabi upgrade` / `miabi system …` — [one implementation](./pkg/stack/stackcmd/), two front-ends, so neither can drift from the other. Either way the converge is idempotent: re-run it and only what changed is recreated.

Prefer to drive Compose yourself? [`examples/compose/`](./examples/compose/) brings up the same stack.

</details>

Full options, the `/etc/miabi/miabi.yaml` manifest, the built-in registry, and custom gateway config are in the **[installation docs](https://docs.miabi.io/docs/getting-started/installation)**. Already running containers on the server? See **[install on a server you already use](https://docs.miabi.io/docs/getting-started/existing-server)**.

**Then grow it.** Growth is additive: adding a node, a cluster, or a region never rebuilds what already runs.

| Step | You add | Guide |
| --- | --- | --- |
| 1 | More servers at the same site, as a cluster with replicas and failover | [One cluster, several servers](https://docs.miabi.io/docs/use-cases/swarm-cluster) |
| 2 | Another region, provider, or office, as its own location | [Several clusters as regions](https://docs.miabi.io/docs/use-cases/multi-region) |
| 3 | Storage that survives a node failure | [Replicated storage](https://docs.miabi.io/docs/use-cases/replicated-storage) |

---

## Why Miabi

A cloud is a control plane, not somebody else's datacenter. The hardware is cheap and everywhere: a VPS, a dedicated server, a rack in your office. What you rent from a public cloud is the layer on top — regions, tenants, managed databases, load balancing, IAM, an API. Miabi is that layer, open source, on machines you choose.

**Docker Compose isn't enough** to run it: no rolling updates, no rollback, no TLS, no multi-tenancy, no second server. **Kubernetes is overkill**: a service mesh just for canary, Argo CD or Flux just for GitOps, a federation layer for multiple regions, and a platform team to keep it all running. Miabi delivers the same outcomes on plain Docker, with the pieces built in rather than assembled.

Four things set it apart:

**One control plane, many locations.** A single Miabi instance drives clusters in other regions, at other providers, and on your own premises. Each location serves its traffic through its own gateway, so users reach apps close to them. Nodes connect through an agent that dials out, so a site behind NAT or a firewall joins the same way a cloud VM does.

**Multi-tenancy from day one.** Every app, database, domain, volume, registry image, secret, backup, and deployment belongs to a **workspace**, on its own isolated network, with its own quotas and encryption key. That is what lets you offer your cloud to other people: teams, customers, students, or whole organizations with their own sign-in.

**No provider lock-in, in either direction.** Mix providers freely, and move when prices or requirements change. Whole workspaces are portable between locations and between Miabi installs, with their data.

**Production delivery without the assembly.** Rolling and canary deployments with weighted traffic splitting, GitOps, CI/CD pipelines, and traffic analytics with zero instrumentation, because every request already flows through [Goma Gateway](https://github.com/jkaninda/goma-gateway).

Everything in the console is also in the REST API, the CLI, and the Terraform provider.

---

## Your cloud, service by service

What you would expect from a cloud provider, and where it lives in Miabi.

| On a public cloud | In Miabi |
| --- | --- |
| Regions and zones | **Locations** and clusters, on any provider or on-prem |
| Compute | **Applications**, jobs, cron jobs, and GPU workloads, from Git, an image, or a template |
| Managed databases | PostgreSQL, MySQL, MariaDB, Redis, libSQL, and MongoDB, with backups and in-place upgrades |
| Disks and file storage | **Volumes** — node-local, NFS, CIFS/SMB, or replicated storage classes |
| Load balancers and certificates | Per-location **gateways**, domains, and automatic TLS |
| Private networks | An isolated network per workspace |
| Container registry | Built-in registry, namespaced per workspace |
| Accounts and projects | **Organizations** and **workspaces** |
| IAM | RBAC, SSO, 2FA, passkeys, service accounts, API tokens |
| Service tiers and limits | **Plans and quotas**, with node pools for dedicated hardware |
| CI/CD | Pipelines, build runners, GitOps, Git push deploy |
| Monitoring and logs | Metrics, traffic and web analytics, logs, alerts, audit log |
| Marketplace | 50+ versioned templates |
| Infrastructure as code | `miabi.io/v1` manifests, Terraform / OpenTofu provider, CLI, REST API |

---

## Where it runs

Pick a topology; any of them pairs with any audience in [Who it's for](#who-its-for).

| Topology | Fits when | Guide |
| --- | --- | --- |
| One server | You accept brief downtime during maintenance | [One server](https://docs.miabi.io/docs/use-cases/single-node) |
| Homelab | Workloads run at home, with a VPS in front for public apps | [Homelab](https://docs.miabi.io/docs/use-cases/homelab) |
| One cluster, several servers | Stateless apps must keep running when a server fails | [One cluster, several servers](https://docs.miabi.io/docs/use-cases/swarm-cluster) |
| Several clusters as regions | Servers span regions, providers, or offices, including sites behind NAT | [Several clusters as regions](https://docs.miabi.io/docs/use-cases/multi-region) |
| Replicated storage | Databases and stateful apps must keep their data through a node failure (three nodes or more per cluster) | [Replicated storage](https://docs.miabi.io/docs/use-cases/replicated-storage) |

> [!NOTE]
> **Regions are not high availability.** Each location is an independent cluster: an app runs in one location, and Miabi does not replicate data or fail over between locations; moving one is a deliberate migration. Within a location, several nodes keep stateless apps running through a node failure, and replicated storage does the same for databases and stateful apps.

Most of this works in the Community edition. Enterprise features mainly help you govern many tenants: extra organizations, plan placement, node pools, and branding.

---

## Features

### Locations, clusters & nodes

- **Several clusters as locations** — one control plane drives clusters in other regions, providers, or sites, each serving its traffic through its own gateway; workspaces pick a location
- **Nodes** — the [node agent](https://github.com/miabi-io/agent) dials out to the control plane, so a node works behind NAT and firewalls
- **Cluster mode** — optional Docker Swarm with encrypted overlay networks; apps run as replicated services and move off a failed node
- **Placement** — pin an app, database, volume or job to a node by name; node pools and Enterprise plan placement keep a plan's workspaces on its own hardware
- **Live migration between locations** (Enterprise) — an app with its volumes and databases, with near-zero downtime
- **Docker import** of existing containers, volumes and networks, and **housekeeping** that reconciles drift and reclaims disk

### Compute: applications & deployments

- Deploy from a **Git repo**, a **Docker image**, or a **marketplace template**; buildpacks build repos without a Dockerfile
- **Releases** with one-click **rollback**, **zero-downtime** rolling updates, and **canary** releases with weighted traffic splitting
- **Environments** — promotion between stages, with approval gates
- **Jobs** — one-off commands in an app's runtime, plus declarative `Job` and `CronJob` manifests
- **Stacks** — groups of apps, importable from a `docker-compose.yml`
- **GPUs** — cards allocated per app or job, GPU-aware placement, and GPU settings kept on Docker Compose import
- Env vars, a workspace **secret vault**, per-app **resource limits**, and a **timeline** of lifecycle events
- **Built-in container registry**, namespaced per workspace, on local storage or S3/MinIO (Enterprise):
  ```bash
  docker login <registry> -u <workspace-name> -p <api-token>
  ```

### Networking, domains & TLS

- **Domains** with DNS-verified ownership and workspace-owned **middlewares**, routed through Goma Gateway
- **Automatic TLS** — HTTP-01 by default, **wildcard / DNS-01** through a connected DNS provider, or uploaded **custom certs**
- **An isolated network per workspace**, drawn from a managed pool so a busy host never runs out of Docker networks
- Per-node **edge gateways** and on-demand **port forwarding** to managed databases

### Databases, storage & backups

- **Databases** — PostgreSQL, MySQL, MariaDB, Redis, libSQL and MongoDB, with managed credentials, in-place **version upgrades**, and `DatabaseInstance` manifests
- **Volumes** — node-local by default, or **shared**: NFS, CIFS/SMB, or a storage class on a filesystem every node mounts, such as CephFS, so a service fails over to another node with its data
- **Backups** — scheduled and manual backups and restores of databases and volumes to **local, MinIO or S3**; console backups and restores run in the background and notify you when they finish
- **Portable workspace backups** — a whole workspace in one bundle, sealed with a passphrase when one is set, restorable on any install
- **Workspace migration** — move a workspace and its data to another Miabi install
- **Platform backup** (Enterprise) — back up and restore the control plane itself

### Tenancy, identity & access

- **Workspaces and organizations** — members and invitations; organizations are tenant realms with their own owner, workspace cap, SSO provider and, optionally, **dedicated locations**
- **Plans & quotas**, per-workspace **encryption keys** with rotation and crypto-shred on delete, and **sealed secrets** safe to commit to Git
- **Sign-in** — email or username, **2FA (TOTP)**, **passkeys**, API tokens and **service accounts**
- **SSO** — OAuth 2.0 / OIDC (GitHub, Google, any OIDC provider); Enterprise adds **SAML 2.0**, **SCIM** and **LDAP / Active Directory**, with directory groups mapped to roles
- **RBAC** — **Owner · Admin · Developer · Viewer**; Enterprise adds custom roles and per-resource policies
- **Restricted container profile** — app and job containers run as an unprivileged UID with `no-new-privileges`

### Automation: CI/CD, GitOps & API

- **Pipelines** as code, run on dedicated **build runners** that keep build load off app nodes
- **GitOps** — pull-based reconciliation from `miabi.io/v1` manifests, or a one-shot `miabi apply` with dry-run, diff and prune; no Argo CD or Flux to run
- **Git push deploy**, stored Git and registry credentials, signed **webhooks**, and **notifications**
- **[Examples](https://github.com/miabi-io/examples)** — complete CI/CD and GitOps for Node.js, Go, Python, PHP, Laravel, Java and Spring Boot apps, deployable as-is
- REST + OpenAPI everywhere, a **CLI**, a [Terraform / OpenTofu provider](https://github.com/miabi-io/terraform-provider-miabi), and **`miabi mcp`**, which exposes the platform to AI agents, read-only by default

### Observability & operations

- Container and workspace **metrics** with history, **Prometheus** integration, and health endpoints
- **Analytics with no instrumentation** — traffic, p50/p95/p99 latency split between gateway and app, error rate, Apdex, and cookieless web analytics; IPs are never stored
- **Alerts and notifications** — a per-user inbox for failed deploys, finished backups and other events
- **Logs** — deployment, pipeline, job and backup logs kept with retention and full download, plus live tailing
- **Audit log** of every change, streamed to a **SIEM** over syslog or webhook (Enterprise)
- **Admin platform** — nodes, clusters, organizations, users, plans, settings, SSO and license
- **The console in 10 languages** — English, French, German, Spanish, Italian, Portuguese, Simplified and Traditional Chinese, Japanese and Korean, chosen per user

### Marketplace

More than 50 official, versioned templates: databases (PostgreSQL, MySQL, MongoDB, Redis, Valkey), Git (Gitea, Forgejo, GitLab), monitoring (Grafana, Uptime Kuma, Umami, Matomo), identity (Keycloak, authentik, Vaultwarden), AI (Open WebUI, Qdrant), and apps such as WordPress, Ghost, Nextcloud and n8n. Browse them at **[marketplace.miabi.io](https://marketplace.miabi.io/)**.

---

## Screenshots

<table>
  <tr>
    <td width="50%" align="center"><strong>Nodes &amp; cluster</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/nodes-cluster.png" alt="Multi-node and cluster management" width="420"/></td>
    <td width="50%" align="center"><strong>Deploy an application</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/deploy-new-app.png" alt="Deploy a new application from Git, image, or template" width="420"/></td>
  </tr>
  <tr>
    <td width="50%" align="center"><strong>Managed databases</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/databases.png" alt="Managed databases" width="420"/></td>
    <td width="50%" align="center"><strong>Route flow &amp; canary</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/route-flow.png" alt="A route's request flow: gateway, middlewares, canary traffic split and live traffic per release" width="420"/></td>
  </tr>
  <tr>
    <td width="50%" align="center"><strong>GitOps</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/gitops-deployment.png" alt="Declarative, pull-based reconciliation from miabi.io/v1 manifests" width="420"/></td>
    <td width="50%" align="center"><strong>Analytics</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/analytics-overview.png" alt="Analytics overview" width="420"/></td>
  </tr>
</table>

<details>
<summary>More screenshots — pipelines, domains, backups, monitoring, marketplace, admin</summary>

<table>
  <tr>
    <td width="50%" align="center"><strong>Platform admin</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/admin-platform.png" alt="Platform admin" width="420"/></td>
    <td width="50%" align="center"><strong>Domains, routes &amp; TLS</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/domains-routes.png" alt="Domains, routes, and automatic TLS" width="420"/></td>
  </tr>
  <tr>
    <td width="50%" align="center"><strong>CI/CD pipelines</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/pipelines.png" alt="CI/CD pipelines with live per-step logs" width="420"/></td>
    <td width="50%" align="center"><strong>Backups</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/backups.png" alt="Scheduled and manual backups" width="420"/></td>
  </tr>
  <tr>
    <td width="50%" align="center"><strong>Monitoring</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/monitoring.png" alt="Container and workspace monitoring" width="420"/></td>
    <td width="50%" align="center"><strong>Marketplace</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/marketplace.png" alt="Marketplace templates" width="420"/></td>
  </tr>
  <tr>
    <td width="50%" align="center"><strong>Application overview</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/application-overview.png" alt="Application overview and deployment history" width="420"/></td>
    <td width="50%" align="center"><strong>HTTP traffic analytics</strong><br/><img src="https://raw.githubusercontent.com/miabi-io/miabi/main/docs/screenshots/analytics-http-traffic.png" alt="HTTP traffic analytics" width="420"/></td>
  </tr>
</table>

</details>

---

## How Miabi compares

Coolify, Dokploy, and CapRover are self-hosted, open-source tools for deploying apps to a server. Miabi does that too, and all four deploy from Git or a Docker image with automatic HTTPS. Where Miabi differs is in what it takes to run a cloud rather than a server: several regions, several tenants, and everything driven by an API. The table covers only the differences.

| Feature | Miabi | Coolify | Dokploy | CapRover |
| --- | :---: | :---: | :---: | :---: |
| **Infrastructure** | | | | |
| Multiple clusters & regions | ✅ | ❌ | ❌ | ❌ |
| Multi-node deployments | ✅ | Partial | Partial | Partial |
| Live migration between locations (app, volumes & databases, near-zero downtime) | ✅ (Enterprise) | ❌ | ❌ | ❌ |
| Workspace migration to another install, with data | ✅ | ❌ | ❌ | ❌ |
| Docker import (adopt existing containers) | ✅ | ❌ | ❌ | ❌ |
| **Tenancy & access** | | | | |
| Multi-tenancy & shared hosting (isolated workspaces) | ✅ | ❌ | ❌ | ❌ |
| Organizations, teams & RBAC | ✅ | Limited | ❌ | ❌ |
| SAML / LDAP | ✅ (Enterprise) | ❌ | ❌ | ❌ |
| Audit logs | ✅ | ❌ | ❌ | ❌ |
| **Delivery** | | | | |
| Canary deployments | ✅ | ❌ | ❌ | ❌ |
| Zero-downtime deployments | ✅ | Limited | Limited | Limited |
| Built-in CI/CD pipelines | ✅ | ❌ | ❌ | ❌ |
| GitOps (no extra controller) | ✅ | ❌ | ❌ | ❌ |
| Declarative manifests (`miabi apply`) | ✅ | ❌ | ❌ | ❌ |
| Built-in container registry | ✅ | ❌ | ❌ | ❌ |
| **Secrets & data** | | | | |
| Secret vault (references, rotation redeploys apps) | ✅ | Partial | Partial | ❌ |
| Sealed secrets (encrypted, safe to commit to Git) | ✅ | ❌ | ❌ | ❌ |
| Scheduled backups | ✅ | Partial | Partial | ❌ |
| Portable workspace backups (whole workspace, passphrase-sealed, restore anywhere) | ✅ | ❌ | ❌ | ❌ |
| **API & tooling** | | | | |
| OpenAPI-documented REST API | ✅ | ❌ | Partial | Limited |
| Official CLI | ✅ | ❌ | ❌ | ❌ |
| Terraform provider | ✅ | ❌ | ❌ | ❌ |
| Built-in analytics (privacy-first) | ✅ | ❌ | ❌ | ❌ |

> Compiled from each project's public documentation. These projects move fast — if something here is out of date, please [open a PR](https://github.com/miabi-io/miabi/pulls) and we'll correct it.

---

## Architecture

```
Browser / CLI / API clients
        │
        ▼
Goma Gateway (routing, TLS/ACME)
        │
        ▼
Miabi control plane (single Go binary: REST API + embedded Vue console)
        │
        ├─ asynq worker ── deploys, provisioning, backups
        ├─ PostgreSQL (GORM) · Redis (cache/queue)
        │
        ▼
Locations ── clusters on Docker Engine, optional Swarm per cluster
        ├─ default cluster ── local socket, plus its Swarm members
        ├─ standalone nodes ── outbound agent tunnel, own edge gateway
        └─ remote Swarm clusters ── managers via agent tunnel, own ingress gateway
```

The control plane holds the desired state and the API. Each location runs its own workloads and serves its own traffic through its own gateway. Remote nodes and clusters reach the control plane through an outbound agent tunnel, so a site needs no inbound connection from it.

| Layer | Technology |
| --- | --- |
| Backend | Go 1.27+, [Okapi](https://github.com/jkaninda/okapi) framework, REST + OpenAPI |
| Frontend | Vue 3 + Pinia + Vite, built and statically served by the binary |
| Database | PostgreSQL (GORM) |
| Queue / cache | Redis + Asynq |
| Runtime | Docker Engine 25+ via the Moby SDK for Go (`moby/moby/client`), optional Swarm |
| Reverse proxy / TLS | [Goma Gateway](https://github.com/jkaninda/goma-gateway) |
| Metrics | Prometheus |

The console source lives in [`web/`](./web/) and is embedded into the Go binary, so a deployment is a single image. The node agent is a separate module, [`github.com/miabi-io/agent`](https://github.com/miabi-io/agent): a thin Docker proxy that needs only an outbound connection and the local Docker socket.

---

## Live Demo

Try Miabi without installing anything at **<https://demo.miabi.io>** (password for all accounts: `MiabiDemo2026`).

The demo shows your cloud from the customer's side. It is seeded with **two independent customers across three workspaces**, so tenant isolation and role-based access are visible immediately. Every app, database, domain, volume, and secret belongs to a workspace; one tenant can never see or reach another's resources; a member only sees what their role grants.

| Sign in as | Workspaces | Role | Represents |
|------------|------------|------|------------|
| `admin@acme.demo.miabi.io` | **Acme Inc Prod** · **Acme Inc Dev** | Owner | one org running prod and dev in separate, isolated workspaces |
| `dev@acme.demo.miabi.io` | **Acme Inc Dev** | Developer | a teammate scoped to a single workspace — can't see Acme Inc Prod |
| `admin@startup.demo.miabi.io` | **Startup Prod** | Owner | a different tenant — invisible to Acme |

Switch workspaces from the picker to watch the console re-scope, then sign in as the other customer to confirm the isolation boundary.

> [!IMPORTANT]
> These are **workspace accounts, not the platform admin.** They can't reach the admin platform (nodes, clusters, locations, users, plans, settings, licensing). To explore the operator's side, [install Miabi](#quick-start) — the first account you seed is the platform admin.

> [!NOTE]
> Demo apps run under a **restricted (non-root) security profile**: each container runs as a dedicated unprivileged user. If you deploy an app, make sure its image can run as non-root, or it will fail to start.

---

## Development

Building from source needs **Go 1.27+**, Node (for the console), a PostgreSQL and a Redis instance, and a reachable Docker socket.

```bash
git clone https://github.com/miabi-io/miabi.git
cd miabi

make run        # API server on :9000, worker embedded
make worker     # standalone background worker (optional)
make build-ui   # build the Vue console into the embedded assets
make test       # unit + integration tests
```

The OpenAPI spec is generated from code annotations in [`internal/routes/`](./internal/routes/) and served at `/docs` and `/openapi.json` on any running instance.

---

## Ecosystem

Miabi is part of a family of self-hosting tools by the same author:

| Project | What it is |
| --- | --- |
| [Okapi](https://github.com/jkaninda/okapi) | The Go web framework Miabi is built on |
| [Goma Gateway](https://github.com/jkaninda/goma-gateway) | Reverse proxy with TLS/ACME |
| [cli](https://github.com/miabi-io/cli) | The official CLI |
| [terraform-provider-miabi](https://github.com/miabi-io/terraform-provider-miabi) | Terraform / OpenTofu provider |
| [agent](https://github.com/miabi-io/agent) | Outbound node agent for multi-node |
| [runner](https://github.com/miabi-io/runner) | Dedicated build and pipeline runner |
| [marketplace](https://github.com/miabi-io/marketplace) | Official app template catalog |
| [examples](https://github.com/miabi-io/examples) | Example apps with complete CI/CD pipelines and GitOps manifests |
| [Posta](https://github.com/goposta/posta) | Self-hosted email delivery and inbound |
| [pg-bkup](https://github.com/jkaninda/pg-bkup) · [mysql-bkup](https://github.com/jkaninda/mysql-bkup) · [mongodb-bkup](https://github.com/jkaninda/mongodb-bkup) · [libsql-bkup](https://github.com/jkaninda/libsql-bkup) · [volume-bkup](https://github.com/jkaninda/volume-bkup) | Backup tools for databases and volumes |

---

## Support & contributing

- **Docs** — <https://docs.miabi.io>
- **Use cases** — [one server to several regions, teams to hosting providers](https://docs.miabi.io/docs/use-cases/overview/)
- **Questions & ideas** — [GitHub Discussions](https://github.com/miabi-io/miabi/discussions)
- **Bugs & features** — [open an issue](https://github.com/miabi-io/miabi/issues). External pull requests are not accepted at the moment; see [CONTRIBUTING.md](./CONTRIBUTING.md)
- **Security** — report vulnerabilities privately to <security@miabi.io>. Please don't file public issues for security problems

If Miabi is useful to you, starring the repo helps other people find it.

---

## License

| Path | License |
| --- | --- |
| Core | **AGPL-3.0-or-later** — [LICENSE](./LICENSE), [NOTICE](./NOTICE) |
| [`pkg/`](./pkg) | **Apache-2.0** — [`pkg/LICENSE`](./pkg/LICENSE) |
| [`internal/enterprise/`](./internal/enterprise) | **Miabi Enterprise License** — [LICENSE.md](./internal/enterprise/LICENSE.md) |

The reusable packages under `pkg/` are the importable half of the project (`pkg/stack` is the host installer and lifecycle engine the CLI drives), so embedding them carries no AGPL obligation — nothing under `pkg/` depends on AGPL-licensed code.

Enterprise features are built with the `enterprise` tag and require a valid commercial license. [LICENSING.md](./LICENSING.md) has the full breakdown.

Miabi's code is open source. Its name is not.
The Miabi name and logos are not covered by these licenses.

Copyright © 2026 Jonas Kaninda
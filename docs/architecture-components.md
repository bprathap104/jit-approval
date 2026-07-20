# Architecture: Argo CD, ephemeral-access, and approval-gate

This document describes the three main pieces of the JIT approval stack — **Argo CD**, **argocd-ephemeral-access**, and **approval-gate-api** — what each owns, and how they are wired together.

For runtime request/response detail, see [end-to-end-approval-workflow.md](./end-to-end-approval-workflow.md). For installing the approval gate on top of stock ephemeral-access, see [MIGRATE-EXISTING-EPHEMERAL.md](./MIGRATE-EXISTING-EPHEMERAL.md). For how `approverGroupTemplate` / `GLOBAL_APPROVER_GROUP` work and plugin prerequisites, see [approver-group-template.md](./approver-group-template.md). For **extension vs plugin** terminology, see [extension-vs-plugin.md](./extension-vs-plugin.md).

There is no separate database. State lives in Kubernetes CRDs (`AccessRequest`, `AccessBinding`, `RoleTemplate`) plus AppProject RBAC.

---

## Big picture

```text
┌──────────────────────────────────────────────────────────────────────────┐
│                         Argo CD (argocd ns)                              │
│  Auth (OIDC) · RBAC · UI · extension proxy                               │
│                                                                          │
│   ┌─────────────────────┐              ┌──────────────────────────────┐  │
│   │ Ephemeral UI        │              │ Approval-gate UI             │  │
│   │ Permission → Request│              │ Approve / Deny               │  │
│   └──────────┬──────────┘              └──────────────┬───────────────┘  │
│              │ /extensions/ephemeral                  │ /extensions/     │
│              │                                        │   approval-gate  │
└──────────────┼────────────────────────────────────────┼──────────────────┘
               │ trusted headers                        │ trusted headers
               ▼                                        ▼
┌──────────────────────────────┐         ┌──────────────────────────────┐
│  argocd-ephemeral-access     │         │  approval-gate-api (:8090)   │
│  (argocd-ephemeral-access ns)│         │  (same ns)                   │
│                              │         │                              │
│  · backend  — create/list    │◄────────│  · annotate approve / deny   │
│    AccessRequests            │  CRs    │  · list by approver group    │
│  · controller — reconcile +  │         └──────────────────────────────┘
│    AppProject RBAC / TTL     │
│  · approval-gate plugin      │
│    (go-plugin in controller) │
└──────────────────────────────┘
```

| Component | One-line role |
|-----------|---------------|
| **Argo CD** | Authenticates users, hosts both UIs, enforces who may invoke which extension, and proxies HTTP with trusted identity headers. |
| **argocd-ephemeral-access** | Owns AccessRequest lifecycle, who may request which role, RoleTemplate rendering, and AppProject RBAC mutation / TTL. |
| **approval-gate-api** | Inserts a human decision: lists team-scoped pending requests and writes approve/deny annotations (never mutates `status` itself). |

The companion **approval-gate plugin** (loaded into the ephemeral controller) and **approval-gate UI** complete the gate; they are part of this repo’s approval-gate product surface alongside the API. approval-gate does **not** define CRDs — it annotates upstream ephemeral-access `AccessRequest`s.

---

## 1. Argo CD

### Role

Argo CD is the **control plane, identity broker, UI host, and trusted reverse proxy** for both extensions.

| Concern | What Argo CD does |
|---------|-------------------|
| **Authentication** | OIDC (Keycloak in the lab) with `groups` and `email` claims |
| **Authorization** | `policy.csv` RBAC: who can invoke which extension; who can see apps/projects |
| **UI hosting** | Extension installer pulls ephemeral + approval-gate UI tarballs into `argocd-server` |
| **Proxy** | With `server.enable.proxy.extension`, forwards `/extensions/<name>/…` to in-cluster backends and injects trusted identity headers |
| **GitOps target** | AppProjects / Applications that receive elevated RBAC after a grant |

### Key configuration

Lab values: [`charts-or-manifests/argocd-values.yaml`](../charts-or-manifests/argocd-values.yaml)

| Setting | Purpose |
|---------|---------|
| `server.enable.proxy.extension: "true"` | Enables reverse-proxy for extension backends |
| `extension.config.ephemeral` | Backend URL → `http://backend.argocd-ephemeral-access.svc.cluster.local` |
| `extension.config.approval-gate` | API URL → `http://approval-gate-api.argocd-ephemeral-access.svc.cluster.local:8090` |
| `rbac.scopes: '[groups, email]'` | So `Argocd-User-Groups` is populated on proxied calls |
| `server.extensions.extensionList` | Installs both UI extensions into `argocd-server` |

### Trusted headers (injected on every proxied call)

| Header | Meaning |
|--------|---------|
| `Argocd-Username` | Authenticated user |
| `Argocd-User-Groups` | Comma-separated OIDC groups |
| `Argocd-Application-Name` | App context for the call |
| `Argocd-Project-Name` | AppProject context |
| `Argocd-Namespace` | Application namespace |
| `Argocd-User-Id` | Optional (Argo CD 3.2+) |

Backends must trust these headers only from Argo CD — never from the browser directly.

### RBAC pattern (lab)

| Role | Can invoke |
|------|------------|
| Developers | `extensions,invoke,ephemeral` only |
| Project admins + SRE | ephemeral **and** `extensions,invoke,approval-gate` |

Admins/SRE also need `applications,get,lab/approval-sentinel` and `projects,get,lab` so the approval-gate UI can use a shared Application as proxy context.

### UI extensions hosted by Argo CD

1. **extension-ephemeral-access** — upstream Permission / Request Access UI  
2. **extension-approval-gate** — this repo’s Approve / Deny system extension  

---

## 2. argocd-ephemeral-access

Upstream project: [argoproj-labs/argocd-ephemeral-access](https://github.com/argoproj-labs/argocd-ephemeral-access) (lab uses **v1.1.0**).

### Role

Provides **just-in-time elevated access** to Argo CD Applications. Without the approval plugin, grants would proceed automatically once a request is valid. With this repo’s plugin, grants stay pending until a human decision.

### Subcomponents

| Piece | Role |
|-------|------|
| **UI extension** | Application toolbar **Permission → Request Access** |
| **Backend** (`Service` `backend`) | HTTP API: list roles, create/list `AccessRequest`s; evaluates `AccessBinding`s |
| **Controller** | Reconciles `AccessRequest`s; calls the approval plugin; patches AppProject RBAC; handles TTL / revoke |

Installed into namespace **`argocd-ephemeral-access`**.

### CRDs (`ephemeral-access.argoproj-labs.io/v1alpha1`)

| CRD | Purpose |
|-----|---------|
| **AccessRequest** | One elevation request (lives in the Argo CD namespace, typically `argocd`) |
| **AccessBinding** | Who may request which role (`subjects` + optional CEL `if` on AppProject) |
| **RoleTemplate** | Policy templates rendered into AppProject roles on grant |

Lab bindings: [`charts-or-manifests/demo/ephemeral-bindings.yaml`](../charts-or-manifests/demo/ephemeral-bindings.yaml)

### Backend API (proxied as `/extensions/ephemeral/…`)

| Method | Path | Purpose |
|--------|------|---------|
| `GET` | `/roles` | Roles the caller may request |
| `POST` | `/accessrequests` | Create an `AccessRequest` |
| `GET` | `/accessrequests` | List requests for the current user + app |

### Controller ↔ approval-gate plugin

- Transport: **HashiCorp go-plugin** (not HTTP)
- Env: `EPHEMERAL_PLUGIN_PATH=/tmp/plugin/plugin`
- RPCs: `GrantAccess(AccessRequest, Application)`, `RevokeAccess(...)`
- Plugin outcomes map to CR state: `grant-pending` → stays `requested`; `granted` / `denied` → terminal states

Controller plugin install: [`charts-or-manifests/demo/controller-plugin-patch.yaml`](../charts-or-manifests/demo/controller-plugin-patch.yaml)

### AccessRequest state machine

```text
created → initiated → requested ─┬─ approve → granted → (TTL) → expired
                                  └─ deny    → denied

Also: invalid | timeout (no decision within request timeout)
```

The controller owns all status transitions. The approval-gate API only writes annotations.

---

## 3. approval-gate-api

### Role

A small **Go HTTP service** (this repo) that:

1. Lists `AccessRequest`s filtered to the caller’s approver group (or a global SRE group)
2. On Approve / Deny, **only patches annotations** — it never sets `status.requestState`
3. Relies on the controller + plugin to advance state and provision RBAC

Source: [`approval-gate/cmd/api`](../approval-gate/cmd/api/)  
Helm chart: [`charts-or-manifests/approval-gate/`](../charts-or-manifests/approval-gate/)  
Service: `approval-gate-api.argocd-ephemeral-access.svc.cluster.local:8090`

### API surface (proxied as `/extensions/approval-gate/…`)

| Method | Path | Action |
|--------|------|--------|
| `GET` | `/healthz` | Health probes |
| `GET` | `/accessrequests?status=` | List (group-filtered) |
| `POST` | `/accessrequests/{ns}/{name}/approve` | Set approve annotations |
| `POST` | `/accessrequests/{ns}/{name}/deny` | Set deny annotations |

### Annotations (API writes / plugin reads)

| Annotation | Meaning |
|------------|---------|
| `jit-approval.io/approved-by` | Approver username |
| `jit-approval.io/denied-by` | Denier username |
| `jit-approval.io/decision-at` | RFC3339 timestamp |
| `jit-approval.io/decision-message` | Optional note |

### Environment variables

| Env | Lab default | Role |
|-----|-------------|------|
| `PORT` | `8090` | Listen port |
| `APPROVER_GROUP_TEMPLATE` | `argocdaz-am-%s-admin` | Per-project admin group (`%s` = AppProject name) |
| `GLOBAL_APPROVER_GROUP` | `argocdaz-sre-admin` | Cross-project approvers; empty disables |

The same template / global envs are also set on the **controller** (inherited by the plugin) for pending-message text.

### Related pieces (same product)

| Artifact | Role |
|----------|------|
| **approval-gate plugin** (`approval-gate/cmd/plugin`) | Returns Pending until annotations exist; then Granted or Denied |
| **approval-gate UI** (`approval-gate/ui/`) | System extension for Approve / Deny; layout mirrors ephemeral-access `ui/`; always uses sentinel app context `argocd:approval-sentinel` / project `lab` |

---

## How they link together

### Request flow

```text
1. Developer clicks Permission → Request Access
       │
       ▼
2. argocd-server proxies to ephemeral backend
       │  creates AccessRequest (initiated → requested)
       ▼
3. Ephemeral controller calls approval-gate plugin
       │  no annotation → GrantStatusPending (stays requested)
       ▼
4. Project admin opens approval-gate UI → Approve / Deny
       │
       ▼
5. argocd-server proxies to approval-gate-api
       │  patches approved-by / denied-by annotations
       ▼
6. Controller re-reconciles → plugin returns Granted or Denied
       ├── Granted → patch AppProject RBAC; status = granted (TTL)
       └── Denied  → status = denied; no AppProject change
```

### Responsibility boundaries

| Question | Answered by |
|----------|-------------|
| Who may **request** elevated access? | `AccessBinding` subjects + CEL (ephemeral-access) |
| Who may **open** the approval UI? | Argo CD RBAC `extensions,invoke,approval-gate` |
| Who may **see / decide** a given request? | approval-gate-api group filter (`APPROVER_GROUP_TEMPLATE` / `GLOBAL_APPROVER_GROUP`) |
| When is access **actually granted**? | Plugin `Granted` → controller patches AppProject `spec.roles[].groups` |
| How long does access last? | ephemeral-access `backend.defaultAccessDuration` (lab: 2m) |

### Wiring cheat sheet

```text
Argo CD ──proxy──▶ backend.argocd-ephemeral-access.svc.cluster.local
Argo CD ──proxy──▶ approval-gate-api.argocd-ephemeral-access.svc.cluster.local:8090

Controller ──go-plugin──▶ /tmp/plugin/plugin  (approval-gate plugin)

approval-gate-api ──patch annotations──▶ AccessRequest CRs
Controller + plugin ──update status + AppProject──▶ grant / deny / expire
```

### Lab identity model (example)

| Project | Developer group (requesters) | Admin group (approvers) |
|---------|------------------------------|-------------------------|
| `app1` / `app2` / `app3` | `argocdaz-am-<project>-developer` | `argocdaz-am-<project>-admin` |
| *(all)* | — | `argocdaz-sre-admin` |

Identity path: LDAP → Keycloak (`groups` claim) → Argo CD.

---

## Where config lives

| Path | Component |
|------|-----------|
| `charts-or-manifests/argocd-values.yaml` | Argo CD: OIDC, proxies, RBAC, UI extensions |
| Upstream ephemeral-access `install.yaml` | Backend, controller, CRDs |
| `charts-or-manifests/demo/controller-plugin-patch.yaml` | Install approval plugin into controller |
| `charts-or-manifests/demo/ephemeral-config.yaml` | Requeue / timeout / access duration |
| `charts-or-manifests/demo/ephemeral-bindings.yaml` | RoleTemplate + AccessBindings |
| `charts-or-manifests/approval-gate/` | approval-gate-api Deployment + Service + RBAC |
| `charts-or-manifests/demo/applications.yaml` | Demo apps + `approval-sentinel` |

---

## Related docs

- [end-to-end-approval-workflow.md](./end-to-end-approval-workflow.md) — full runtime sequence, payloads, state machine
- [MIGRATE-EXISTING-EPHEMERAL.md](./MIGRATE-EXISTING-EPHEMERAL.md) — what to add on top of stock ephemeral-access
- [`lab/README.md`](../lab/README.md) — lab install and identity setup

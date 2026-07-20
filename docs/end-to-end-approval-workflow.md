# End-to-end JIT approval workflow

This document describes what happens when a developer clicks **Permission → Request Access**, how the **approval-gate** shows only requests for the same AppProject/team, and how **Approve / Deny** moves an `AccessRequest` from `requested` to `granted` or `denied`.

For how `approverGroupTemplate` / `GLOBAL_APPROVER_GROUP` work and what must be in place for the plugin, see [approver-group-template.md](./approver-group-template.md).

The system is built on [argocd-ephemeral-access](https://github.com/argoproj-labs/argocd-ephemeral-access) (v1.1.0) plus this repo’s **approval-gate** API, UI, and controller plugin. There is no separate database — state lives in Kubernetes CRDs.

---

## Components

| Component | Role |
|-----------|------|
| **Ephemeral-access UI** (upstream extension) | Application toolbar **Permission** button and **Request Access** flyout |
| **Ephemeral-access backend** | Creates/lists `AccessRequest` CRs; evaluates `AccessBinding`s |
| **Ephemeral-access controller** | Reconciles `AccessRequest`s; calls the approval plugin; patches AppProject RBAC |
| **Approval-gate plugin** | Gates `GrantAccess` until an approve/deny annotation is present |
| **Approval-gate API** | Lists requests filtered by approver group; writes approve/deny annotations |
| **Approval-gate UI** | System extension where project admins Approve / Deny |

Key source paths:

- `approval-gate/cmd/api/main.go` — list, approve, deny, team filter
- `approval-gate/cmd/plugin/main.go` — pending / granted / denied plugin responses
- `approval-gate/ui/src/config/client.ts` — UI → proxied API calls
- `charts-or-manifests/demo/ephemeral-bindings.yaml` — who may request which role
- `charts-or-manifests/argocd-values.yaml` — proxy extensions + Argo CD RBAC

---

## Identity and team model

LDAP → Keycloak (`groups` claim) → Argo CD. Lab uses **one developer group and one admin group per AppProject**, plus a **global SRE admin group**:

| Project | Developer group (requesters) | Admin group (approvers) |
|---------|------------------------------|-------------------------|
| `app1` | `argocdaz-am-app1-developer` | `argocdaz-am-app1-admin` |
| `app2` | `argocdaz-am-app2-developer` | `argocdaz-am-app2-admin` |
| `app3` | `argocdaz-am-app3-developer` | `argocdaz-am-app3-admin` |
| *(all)* | — | `argocdaz-sre-admin` (`sre-admin1`) |

`argocdaz-sre-admin` may approve elevated-access requests for **any** AppProject, in addition to the per-project admin groups.

Argo CD injects trusted headers into proxied extension calls:

- `Argocd-Username`
- `Argocd-User-Groups` (comma-separated)
- `Argocd-Application-Name`, `Argocd-Project-Name`, `Argocd-Namespace`

---

## High-level sequence

```text
Developer (Permission → Request Access)
        │
        ▼
argocd-server ──proxy──▶ ephemeral backend
        │                   │
        │                   └── creates AccessRequest CR (status → initiated → requested)
        │
        ▼
ephemeral controller ──▶ approval-gate plugin
        │                      │
        │                      └── no annotation → GrantStatusPending (stays requested)
        │
Project admin (approval-gate UI → Approve / Deny)
        │
        ▼
argocd-server ──proxy──▶ approval-gate API
        │                   │
        │                   └── annotates AccessRequest (approved-by / denied-by)
        │
        ▼
controller re-reconciles ──▶ plugin returns Granted or Denied
        │
        ├── Granted → patch AppProject RBAC; status = granted (TTL)
        └── Denied  → status = denied; no AppProject change
```

Examples below use lab identities (`app1-dev1` / `app1-admin1`) and Application `app1-demo` in AppProject `app1`. Field shapes match ephemeral-access **v1.1.0** and this repo’s approval-gate API/UI.

### Payloads along the sequence

#### 0. Headers Argo CD injects into every proxied extension call

| Header | Example (developer → ephemeral) | Example (admin → approval-gate) |
|--------|----------------------------------|----------------------------------|
| `Argocd-Username` | `app1-dev1` | `app1-admin1` |
| `Argocd-User-Groups` | `argocdaz-am-app1-developer` | `argocdaz-am-app1-admin` |
| `Argocd-Application-Name` | `argocd:app1-demo` | `argocd:approval-sentinel` (UI sentinel) |
| `Argocd-Project-Name` | `app1` | `lab` |
| `Argocd-Namespace` | `argocd` | `argocd` |
| `Argocd-User-Id` | optional (Argo CD 3.2+) | optional |

Browser → `argocd-server` uses session cookies; `argocd-server` → backend/API adds the trusted headers above.

---

#### 1. Developer UI → ephemeral backend (via `/extensions/ephemeral`)

**List roles** — `GET /extensions/ephemeral/roles`

Request: headers only (no body).

Response:

```json
{
  "items": [
    {
      "roleName": "elevated-admin",
      "roleDisplayName": "Elevated Admin"
    }
  ]
}
```

**Create request** — `POST /extensions/ephemeral/accessrequests`

```json
{
  "roleName": "elevated-admin"
}
```

Response (`AccessRequestResponseBody`):

```json
{
  "name": "app1-demo-app1-dev1-elevated-admin-<suffix>",
  "namespace": "argocd",
  "username": "app1-dev1",
  "permission": "Elevated Admin",
  "role": "elevated-admin",
  "requestedAt": "2026-07-18T11:30:00Z",
  "status": "INITIATED",
  "message": ""
}
```

`status` is uppercased CR state: `INITIATED` → `REQUESTED` → `GRANTED` / `DENIED` / …

**Poll** — `GET /extensions/ephemeral/accessrequests` → `{ "items": [ /* same shape */ ] }` filtered to the current user + application from the headers.

---

#### 2. Ephemeral backend → Kubernetes (`AccessRequest` CR)

Created in the Argo CD control-plane namespace (lab: `argocd`):

```yaml
apiVersion: ephemeral-access.argoproj-labs.io/v1alpha1
kind: AccessRequest
metadata:
  name: app1-demo-app1-dev1-elevated-admin-<suffix>
  namespace: argocd
spec:
  duration: 2m                    # from backend.defaultAccessDuration
  subject:
    username: app1-dev1
    userId: null                  # set when Argocd-User-Id is present
  application:
    name: app1-demo
    namespace: argocd
  role:
    templateRef:
      name: elevated-admin
      namespace: argocd-ephemeral-access
    ordinal: 20
    friendlyName: Elevated Admin
status:
  requestState: initiated         # then requested while plugin returns Pending
  targetProject: app1             # filled by controller on init
  history:
    - transitionTime: "2026-07-18T11:30:00Z"
      status: initiated
      details: null
```

While waiting for approval there are **no** `jit-approval.io/*` annotations yet.

---

#### 3. Controller → approval-gate plugin (`GrantAccess` RPC)

Transport: HashiCorp go-plugin (not HTTP). Args:

| Arg | Content |
|-----|---------|
| `AccReq` | Full `AccessRequest` object (spec + status + annotations) |
| `App` | Target Argo CD `Application` (e.g. `app1-demo`) |

**Before decision** — plugin response:

```go
GrantResponse{
  Status:  "grant-pending",  // plugin.GrantStatusPending
  Message: "Awaiting approval from **argocdaz-am-app1-admin** or **argocdaz-sre-admin** in the approval-gate extension.",
}
```

Controller maps `grant-pending` → CR `status.requestState = requested` and requeues (~15s).

---

#### 4. Project admin UI → approval-gate API (via `/extensions/approval-gate`)

UI always sends sentinel proxy context (in addition to identity headers Argo CD injects):

```http
Argocd-Application-Name: argocd:approval-sentinel
Argocd-Project-Name: lab
Content-Type: application/json
```

**List pending** — `GET /extensions/approval-gate/accessrequests?status=requested`

Response (array of `accessRequestView`; only rows the caller’s group may approve):

```json
[
  {
    "name": "app1-demo-app1-dev1-elevated-admin-<suffix>",
    "namespace": "argocd",
    "username": "app1-dev1",
    "applicationName": "app1-demo",
    "applicationNamespace": "argocd",
    "targetProject": "app1",
    "approverGroup": "argocdaz-am-app1-admin",
    "globalApproverGroup": "argocdaz-sre-admin",
    "roleTemplate": "elevated-admin",
    "roleFriendlyName": "Elevated Admin",
    "requestState": "requested",
    "createdAt": "2026-07-18T11:30:00Z"
  }
]
```

**Approve** — `POST /extensions/approval-gate/accessrequests/argocd/<name>/approve`

```json
{ "message": "OK for hotfix" }
```

**Deny** — same path with `/deny` and the same optional body.

Response: same view object, plus decision fields, e.g. after approve:

```json
{
  "name": "app1-demo-app1-dev1-elevated-admin-<suffix>",
  "namespace": "argocd",
  "username": "app1-dev1",
  "targetProject": "app1",
  "approverGroup": "argocdaz-am-app1-admin",
  "globalApproverGroup": "argocdaz-sre-admin",
  "roleTemplate": "elevated-admin",
  "requestState": "requested",
  "createdAt": "2026-07-18T11:30:00Z",
  "approvedBy": "app1-admin1",
  "decisionMessage": "OK for hotfix"
}
```

(`requestState` is still `requested` here — the API only writes annotations; the controller/plugin advance the state.)

---

#### 5. Approval-gate API → Kubernetes (annotation patch)

The API **updates** the existing `AccessRequest` metadata (does not set `status.requestState`):

```yaml
metadata:
  annotations:
    jit-approval.io/approved-by: app1-admin1      # or denied-by on Deny
    jit-approval.io/decision-at: "2026-07-18T11:31:05Z"
    jit-approval.io/decision-message: "OK for hotfix"   # if provided
# prior approve/deny annotation of the opposite kind is cleared
```

---

#### 6. Controller re-reconcile → plugin → final CR / AppProject

Plugin reads annotations and returns:

| Decision | `GrantResponse.Status` | `GrantResponse.Message` (example) |
|----------|------------------------|-----------------------------------|
| Approve | `granted` | `Access approved by **app1-admin1** via approval-gate.` |
| Deny | `denied` | `Access denied by **app1-admin1** via approval-gate.` |

**On Granted**, controller:

1. Renders `RoleTemplate` `elevated-admin` for project/app.
2. Patches AppProject `app1` — ensures role exists, syncs policies, adds subject to `spec.roles[].groups`.
3. Sets CR status:

```yaml
status:
  requestState: granted
  targetProject: app1
  expiresAt: "2026-07-18T11:33:05Z"   # now + spec.duration
  history:
    - { status: initiated, ... }
    - { status: requested, details: "Awaiting approval from **argocdaz-am-app1-admin** or **argocdaz-sre-admin** ..." }
    - { status: granted, details: "Access approved by **app1-admin1** via approval-gate." }
```

Illustrative AppProject role fragment after grant:

```yaml
# AppProject app1 — elevated role groups (conceptually)
spec:
  roles:
    - name: <rendered-elevated-role>
      policies:
        - "p, <role>, applications, get, app1/app1-demo, allow"
        # ... sync, update, action/*, logs, exec, ...
      groups:
        - app1-dev1
```

**On Denied**, controller sets `status.requestState: denied` (history details from plugin message) and does **not** change AppProject RBAC.

**On TTL expiry**, controller removes the username from the role groups, sets `expired`, and calls plugin `RevokeAccess` → `{ Status: "revoked", Message: "Ephemeral access revoked (TTL expired or revoked)." }`.

---

## Phase 1 — Permission button and Request Access

### UI (upstream ephemeral-access)

1. Developer logs in (e.g. `app1-dev1` in `argocdaz-am-app1-developer`).
2. Opens an Application (e.g. `app1-demo`).
3. Clicks the toolbar **Permission** button (lock icon).
4. The flyout loads available roles and current requests for that user/app.
5. Clicks **Request Access**.

The banner text is configured in `charts-or-manifests/argocd-values.yaml` (`EPHEMERAL_ACCESS_MAIN_BANNER`, default role `elevated-admin`).

### Backend APIs (via Argo CD proxy)

| Method | Path | Purpose |
|--------|------|---------|
| `GET` | `/extensions/ephemeral/roles` | Roles the user may request (from `AccessBinding`s) |
| `POST` | `/extensions/ephemeral/accessrequests` | Create an `AccessRequest` |
| `GET` | `/extensions/ephemeral/accessrequests` | Poll request status for the current user/app |

Proxy target: `http://backend.argocd-ephemeral-access.svc.cluster.local`.

### Who is allowed to request

`AccessBinding` CRs (see `ephemeral-bindings.yaml`) bind:

- **subjects** — LDAP/OIDC groups that may request (e.g. `argocdaz-am-app1-developer`)
- **if** — CEL-style condition on the AppProject (e.g. `project.metadata.name == 'app1'`)
- **roleTemplateRef** — which elevated policies to grant later (`elevated-admin`)

Only a matching binding returns the role in the Permission flyout and allows `POST` to succeed.

### What gets created

An `AccessRequest` CR (`ephemeral-access.argoproj-labs.io/v1alpha1`) is created in the Argo CD namespace (typically `argocd`), with roughly:

- `spec.subject.username` — requester
- `spec.application` — target Application name/namespace
- `spec.role.templateRef` — e.g. `elevated-admin`
- `status.requestState` — starts as `initiated`, then becomes `requested` while waiting for approval
- `status.targetProject` — AppProject name (set during controller init)

Duration comes from `backend.defaultAccessDuration` (lab: **2m** in `ephemeral-config.yaml`). Pending requests are requeued every **15s**.

---

## Phase 2 — Controller + plugin keep the request pending

1. The ephemeral-access **controller** reconciles the new `AccessRequest`.
2. It initializes status (`initiated`) and records `targetProject`.
3. It calls the **approval-gate plugin** `GrantAccess` (HashiCorp go-plugin).
4. With neither approve nor deny annotation present, the plugin returns **`GrantStatusPending`** and a message like:  
   `Awaiting approval from **argocdaz-am-<project>-admin** or **argocdaz-sre-admin** in the approval-gate extension.`
5. The controller maps that to CR status **`requested`** and requeues until a decision appears (or timeout).

Plugin logic (`approval-gate/cmd/plugin/main.go`):

| Annotation present | Plugin status | CR status (after controller) |
|--------------------|---------------|------------------------------|
| none | `grant-pending` | `requested` |
| `jit-approval.io/approved-by` | `granted` | `granted` (after AppProject patch) |
| `jit-approval.io/denied-by` | `denied` | `denied` |

---

## Phase 3 — Approval-gate UI: same-team visibility

### Who can open the UI

Argo CD RBAC grants `extensions,invoke,approval-gate` only to **project admin** roles (not developers). See `argocd-values.yaml`.

### How listing is filtered

1. Admin opens the **approval-gate** system extension (`/extensions/approval-gate`).
2. UI calls `GET /extensions/approval-gate/accessrequests?status=requested` (proxied to approval-gate API `:8090`).
3. API lists all `AccessRequest`s, then **keeps only those the caller may approve**.

Team scoping is **approver group ↔ AppProject**, with an optional **global** override:

1. Resolve project: prefer `status.targetProject`, else `Application.spec.project`.
2. Build expected per-project group: `argocdaz-am-<project>-admin` (env `APPROVER_GROUP_TEMPLATE`, default `argocdaz-am-%s-admin`).
3. Include the request if `Argocd-User-Groups` contains that group **or** the configured `GLOBAL_APPROVER_GROUP` (lab: `argocdaz-sre-admin`).

So `app1-admin1` sees requests for AppProject `app1` and **cannot** see or act on `app2` / `app3` requests. Cross-project approve/deny returns **403**.  
`sre-admin1` (in `argocdaz-sre-admin`) sees and can decide requests for **all** AppProjects.

Proxy context: the UI sends sentinel headers (`argocd:approval-sentinel`, project `lab`) so Argo CD’s extension proxy RBAC succeeds for all project admins.

---

## Phase 4 — Approve / Deny → requested → granted / denied

### UI actions

| Button | Client call |
|--------|-------------|
| **Approve** | `POST /extensions/approval-gate/accessrequests/{ns}/{name}/approve` |
| **Deny** | `POST /extensions/approval-gate/accessrequests/{ns}/{name}/deny` |

Optional JSON body: `{ "message": "..." }`.

### What the API does (and does not do)

The approval-gate API **does not** set `status.requestState` directly. It:

1. Re-checks `canApproveProject` (same group rule as list).
2. Ensures current state is `requested` or `initiated` (otherwise **409 Conflict**).
3. Updates annotations on the `AccessRequest`:

| Annotation | Meaning |
|------------|---------|
| `jit-approval.io/approved-by` | Approver username (Approve) |
| `jit-approval.io/denied-by` | Denier username (Deny) |
| `jit-approval.io/decision-at` | RFC3339 timestamp |
| `jit-approval.io/decision-message` | Optional message |

Approve clears any prior deny annotation (and vice versa) before writing the new decision.

### How status actually moves

1. Annotation update triggers controller reconcile (or the next 15s requeue).
2. Plugin reads annotations:
   - **Approve** → `GrantStatusGranted`
   - **Deny** → `GrantStatusDenied`
3. On **Granted**, the controller provisions access, then sets `status.requestState = granted` and `status.expiresAt`.
4. On **Denied**, the controller sets `status.requestState = denied` and does **not** change AppProject RBAC.

---

## Phase 5 — Access provisioning (after Approve)

When the plugin returns Granted, the ephemeral controller:

1. Loads the AppProject for `status.targetProject`.
2. Renders the `RoleTemplate` (`elevated-admin`) policies for that project/application.
3. Patches the AppProject: ensure the role exists, sync policies, add the **requester username** to `role.Groups`.
4. Marks the request **`granted`** with an expiry (`now + access duration`).

Lab `elevated-admin` policies allow get/sync/update/action/logs/exec (and related) on that application.

### Expiry / revoke

When TTL elapses:

1. Controller removes the username from the AppProject role groups.
2. Status becomes **`expired`**.
3. Plugin `RevokeAccess` always returns revoked (cleanup is driven by the controller).

If a request sits too long without approval, it can reach **`timeout`** (`controller.request.timeout`, lab: 30m).

---

## State machine

```text
                 (AccessRequest created)
                          │
                          ▼
                    ┌───────────┐
                    │ initiated │
                    └─────┬─────┘
                          │ plugin Pending
                          ▼
              ┌───────────────────────┐
       ┌──────│      requested        │──────┐
       │      └───────────────────────┘      │
       │ approve annotation                  │ deny annotation
       │ + plugin Granted                    │ + plugin Denied
       ▼                                     ▼
┌─────────────┐                       ┌─────────────┐
│   granted   │── TTL / revoke ──────▶│   expired   │
└─────────────┘                       └─────────────┘

Also possible: invalid | timeout
```

`status.history[]` records transitions (`transitionTime`, `status`, `details`).

---

## Layered authorization summary

| Concern | Mechanism |
|---------|-----------|
| Who may **request** | `AccessBinding.subjects` + `if` on AppProject |
| Who may **open** approval UI | Argo CD RBAC `extensions,invoke,approval-gate` (project admin + SRE roles) |
| Who may **see / decide** a request | Membership in `argocdaz-am-<project>-admin` **or** `GLOBAL_APPROVER_GROUP` (lab: `argocdaz-sre-admin`) |
| When access is **actually granted** | Plugin `Granted` → controller patches AppProject RBAC |
| How long access lasts | `backend.defaultAccessDuration` (lab: 2m) |

---

## Example walkthrough (lab)

1. Login as `app1-dev1` → open Application `app1-demo` → **Permission** → **Request Access**.
2. Ephemeral backend creates `AccessRequest`; plugin keeps it **`requested`**.
3. Login as `app1-admin1` → open **approval-gate**.
4. List shows only AppProject `app1` requests (`argocdaz-am-app1-admin`).
5. Click **Approve** → API sets `jit-approval.io/approved-by=app1-admin1`.
6. Controller + plugin grant → AppProject `app1` role groups include `app1-dev1` → status **`granted`**.
7. After TTL, subject is removed → status **`expired`**.

Alternatively, login as `sre-admin1` (`argocdaz-sre-admin`) after step 2 — the list includes requests from **all** projects.

Deny instead of Approve sets `denied-by` and ends at **`denied`** with no RBAC change.

---

## Observability

While exercising the flow:

```bash
# From lab/
./observe-approval-flow.sh            # approval-gate :8090
./observe-approval-flow.sh ephemeral  # argocd-server proxy traffic
```

Expect traffic: browser → `argocd-server` → `approval-gate-api:8090` / ephemeral backend, plus apiserver writes from the controller and approval-gate API.

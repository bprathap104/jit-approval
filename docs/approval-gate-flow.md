# Approval-gate: before vs after

How elevated access works with stock `argocd-ephemeral-access` versus with **approval-gate**.

We do **not** fork or modify the ephemeral-access source. Upstream stays the same; we swap in a Grant plugin and add an approve/deny API + UI.

## Before (stock ephemeral-access — instant grant)

```mermaid
sequenceDiagram
    actor User
    participant UI as Argo CD UI<br/>(Request Access)
    participant EA as argocd-ephemeral-access<br/>controller
    participant K8s as AppProject / RBAC

    User->>UI: Click Request Access
    UI->>EA: Create AccessRequest
    EA->>EA: Reconcile AccessRequest
    Note over EA: Default / no approval plugin<br/>(or plugin that always grants)
    EA->>K8s: Bind elevated role to user
    EA-->>UI: Access granted
    Note over User,K8s: User has elevated perms<br/>right away
```

```text
Request Access ──► AccessRequest created ──► Controller grants ──► Elevated RBAC applied
                         (almost immediate)
```

## After (with approval-gate)

```mermaid
sequenceDiagram
    actor User
    actor SRE
    participant UI as Argo CD UI<br/>(Request Access)
    participant EA as ephemeral-access<br/>controller
    participant Plugin as approval-plugin
    participant GateUI as approval-gate UI
    participant API as approval-gate API
    participant K8s as AppProject / RBAC

    User->>UI: Click Request Access
    UI->>EA: Create AccessRequest
    EA->>Plugin: GrantAccess?
    Plugin-->>EA: Pending (no approve annotation)
    Note over EA,K8s: Elevated RBAC NOT applied yet

    SRE->>GateUI: Open approval-gate page
    GateUI->>API: List AccessRequests
    SRE->>GateUI: Approve
    GateUI->>API: POST approve
    API->>API: Set annotation<br/>jit-approval.io/approved-by

    EA->>Plugin: GrantAccess? (next reconcile)
    Plugin-->>EA: Granted (annotation present)
    EA->>K8s: Bind elevated role to user
    Note over User,K8s: Only now does user get access
```

```text
BEFORE approval-gate:
  Request Access ──► GRANT ──► elevated access

AFTER approval-gate:
  Request Access ──► PENDING (plugin blocks grant)
         │
         ▼
  SRE Approve (API writes annotation)
         │
         ▼
  Controller rechecks plugin ──► GRANT ──► elevated access
```

## What changed in one picture

```text
                    ┌─────────────────────────────┐
                    │  argocd-ephemeral-access    │
                    │  (same upstream image)      │
                    │                             │
  Request Access ──►│  create AccessRequest       │
                    │           │                 │
                    │           ▼                 │
                    │  call Grant plugin ◄────────┼── BEFORE: plugin says "granted"
                    │           │                 │     (or no gate)
                    │           ▼                 │
                    │  apply elevated RBAC        │── AFTER: our plugin says
                    └─────────────────────────────┘     "pending" until annotation
                              ▲
                              │ approve/deny annotations
                              │
                    ┌─────────┴─────────┐
                    │  approval-gate    │
                    │  UI + API         │
                    └───────────────────┘
```

**Key idea:** “Request Access” still creates the request. Approval-gate changes the **grant decision** — the controller must ask our plugin, and that plugin refuses to grant until an SRE approves.

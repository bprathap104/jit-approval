# Approver group template and approval-plugin prerequisites

This document explains how **`approverGroupTemplate`** maps AppProjects to AD/OIDC groups, how **`globalApproverGroup`** fits in, and the **full prerequisites** for the approval-gate plugin (and its companion API/UI) to work.

Related docs: [architecture-components.md](./architecture-components.md), [end-to-end-approval-workflow.md](./end-to-end-approval-workflow.md), [MIGRATE-EXISTING-EPHEMERAL.md](./MIGRATE-EXISTING-EPHEMERAL.md).

---

## How `approverGroupTemplate` works

### Config

| Layer | Setting |
|-------|---------|
| Helm values | `approverGroupTemplate: "argocdaz-am-%s-admin"` |
| API env | `APPROVER_GROUP_TEMPLATE` |
| Plugin env | Same variable on the ephemeral **controller** pod (inherited by the go-plugin subprocess) |

Default (if unset): `argocdaz-am-%s-admin`.

### Substitution rule

The approval-gate API resolves the AppProject for each `AccessRequest`, then builds the expected AD/OIDC group:

```text
approverGroup = fmt.Sprintf(approverGroupTemplate, projectName)
```

| Template | AppProject | Resulting group |
|----------|------------|-----------------|
| `argocdaz-am-%s-admin` | `app1` | `argocdaz-am-app1-admin` |
| `argocdaz-am-%s-admin` | `app2` | `argocdaz-am-app2-admin` |
| `argocdaz-am-%s-admin` | `payments` | `argocdaz-am-payments-admin` |

**Contract:** the AppProject **name** must match the segment used in your AD group CN. If the project is `app1`, LDAP/OIDC must expose a group literally named `argocdaz-am-app1-admin` (unless you change the template).

### Special cases

| Template shape | Behavior |
|----------------|----------|
| Contains `%s` | One group per AppProject (recommended) |
| No `%s` (e.g. `argocdaz-sre-admin`) | Same fixed group for **every** project — replaces per-project admins |

Use a fixed string only if you want a single shared approver group and **no** team-local admins. For “SRE **and** team admins”, keep the `%s` template and set `globalApproverGroup` separately (below).

### Where it is enforced

```text
AccessRequest → resolve AppProject (status.targetProject or Application.spec.project)
             → want = sprintf(template, project)
             → caller's Argocd-User-Groups must contain want
                  OR globalApproverGroup (if set)
```

- **List** (`GET /accessrequests`): keep only requests the caller may approve.
- **Approve / Deny**: same check; failure → **403**.
- **Plugin pending message**: uses the same template so the UI/history shows who should approve.

The API does **not** invent AD groups. It only checks membership already present in Argo CD’s trusted header `Argocd-User-Groups`.

---

## `globalApproverGroup` (optional)

| Layer | Setting |
|-------|---------|
| Helm values | `globalApproverGroup: "argocdaz-sre-admin"` |
| API / plugin env | `GLOBAL_APPROVER_GROUP` |

- Empty / unset → disabled (per-project groups only).
- When set → that group may list and decide requests for **any** AppProject, **in addition to** the per-project group from the template.

Lab example:

| Who | Groups | Sees |
|-----|--------|------|
| `app1-admin1` | `argocdaz-am-app1-admin` | AppProject `app1` only |
| `sre-admin1` | `argocdaz-sre-admin` | All AppProjects |

---

## Prerequisites for the approval plugin to work

The **plugin** only answers `GrantAccess` / `RevokeAccess` for the ephemeral-access controller. A working JIT approve/deny flow needs the whole chain below.

### A. Baseline platform

1. **Argo CD** running with:
   - `server.enable.proxy.extension: "true"`
   - OIDC (or other IdP) issuing a **`groups`** claim
   - RBAC `scopes` including `groups` (lab: `scopes: '[groups, email]'`)
2. **argocd-ephemeral-access** installed (CRDs + `backend` + `controller`), same major version as the plugin base image (lab: **v1.1.0**).
3. Namespace typically `argocd-ephemeral-access` for backend/controller/API.

### B. Identity and AD/OIDC groups

4. For each AppProject that uses elevation, create matching groups:
   - Requesters: e.g. `argocdaz-am-<project>-developer` (used by `AccessBinding.subjects`)
   - Approvers: e.g. `argocdaz-am-<project>-admin` = `sprintf(approverGroupTemplate, <project>)`
5. Optionally create `GLOBAL_APPROVER_GROUP` (e.g. `argocdaz-sre-admin`) and put SRE users in it.
6. Users must land in Argo CD with those group names in the OIDC token so Argo CD can set `Argocd-User-Groups`.

### C. Ephemeral-access request path

7. **RoleTemplate** defining elevated policies (lab: `elevated-admin`).
8. **AccessBinding** per AppProject: `subjects` = developer groups, `if` = project name, `roleTemplateRef` → RoleTemplate.
9. Applications live in AppProjects whose **names** match the `%s` segment in the template.

Without (7)–(8), developers cannot create `AccessRequest`s at all.

### D. Approval plugin (controller)

10. Custom **approval-plugin** image built from this repo and available to the cluster.
11. Controller Deployment patched so:
    - Init container installs the plugin binary (`plugin-installer`)
    - `EPHEMERAL_PLUGIN_PATH` points at the binary
    - Shared volume mounts the plugin into the controller
12. Controller env (for pending messages) preferably includes:
    - `APPROVER_GROUP_TEMPLATE`
    - `GLOBAL_APPROVER_GROUP` (if used)

Lab patch: `charts-or-manifests/demo/controller-plugin-patch.yaml`.

Without the plugin, the controller grants immediately (stock ephemeral behavior) or fails depending on config — there is no approve/deny gate.

### E. Approval-gate API

13. **approval-gate-api** Deployment + Service (Helm chart `charts-or-manifests/approval-gate`).
14. Env set correctly:
    - `APPROVER_GROUP_TEMPLATE` (same naming as AD)
    - `GLOBAL_APPROVER_GROUP` (optional)
15. API SA can `get/list/watch/update/patch` `AccessRequest`s and `get/list` Applications (resolve project).

### F. Argo CD wiring (UI + proxy)

16. ConfigMaps:
    - `extension.config.ephemeral` → ephemeral backend Service URL
    - `extension.config.approval-gate` → approval-gate-api Service URL (`:8090`)
17. UI extension tarballs installed (`extensionList`: ephemeral + **approval-gate**).
18. RBAC:
    - Developers: `extensions,invoke,ephemeral`
    - Project admins (+ SRE if used): `extensions,invoke,approval-gate` (and usually ephemeral)
    - Approvers: `get` on the **approval-sentinel** Application and its project (proxy context)
19. **approval-sentinel** Application + shared AppProject (lab: project `lab`) so the approval-gate UI can call the proxy with fixed headers.

### G. End-to-end sanity

| Check | Expected |
|-------|----------|
| Developer Request Access | `AccessRequest` → status `requested`; history mentions the approver group(s) |
| Wrong-team admin opens approval-gate | Does not see / cannot decide other projects’ requests (403) |
| Matching project admin Approve | Annotation `jit-approval.io/approved-by` → status `granted` → AppProject role groups updated |
| SRE (if configured) | Sees all projects’ requests |
| Deny | `jit-approval.io/denied-by` → status `denied`; no RBAC grant |

---

## Checklist (copy/paste)

```text
[ ] Argo CD proxy extensions enabled; OIDC groups in scopes
[ ] Ephemeral-access CRDs + backend + controller running
[ ] AD groups: argocdaz-am-<project>-admin match AppProject names
[ ] Optional: GLOBAL_APPROVER_GROUP group + users
[ ] RoleTemplate + AccessBindings applied
[ ] Controller patched with approval-plugin image
[ ] APPROVER_GROUP_TEMPLATE (and optional GLOBAL_APPROVER_GROUP) on API (+ controller)
[ ] approval-gate Helm release healthy (:8090 /healthz)
[ ] Argo CD extension.config.* + extensionList for ephemeral + approval-gate
[ ] RBAC: invoke approval-gate + get approval-sentinel
[ ] Smoke: request → approve → granted
```

---

## Lab defaults

| Setting | Value |
|---------|--------|
| `approverGroupTemplate` | `argocdaz-am-%s-admin` |
| `globalApproverGroup` | `argocdaz-sre-admin` |
| Example project admin | `app1-admin1` ∈ `argocdaz-am-app1-admin` |
| Example global admin | `sre-admin1` ∈ `argocdaz-sre-admin` |

Helm values: `charts-or-manifests/approval-gate/values.yaml`.

# Changes on top of argocd-ephemeral-access

This document lists everything you must add or change **after** installing upstream [argocd-ephemeral-access](https://github.com/argoproj-labs/argocd-ephemeral-access) (lab uses **v1.1.0**), so requests stay pending until a project admin Approves/Denies via the **approval-gate**.

For how the flow behaves at runtime, see [end-to-end-approval-workflow.md](./end-to-end-approval-workflow.md). For lab automation, see `lab/install-k8s.sh`.

**Assumed baseline (already done):**

- Argo CD installed and reachable
- Ephemeral-access CRDs + `backend` + `controller` running (e.g. `install.yaml` for v1.1.0)
- Namespace typically `argocd-ephemeral-access`

---

## Overview — what this repo adds

| Artifact | Purpose |
|----------|---------|
| **approval-plugin** container image | Controller plugin: `GrantAccess` stays Pending until approve/deny annotations exist |
| **approval-gate-api** container image | HTTP API: list / approve / deny `AccessRequest`s, scoped by approver group |
| **approval-gate** Helm chart | Deploys API ServiceAccount, RBAC, Deployment, Service |
| **UI `extension.tar.gz`** | System extension for Approve / Deny in the Argo CD UI |
| **Argo CD values deltas** | Proxy extension configs, RBAC `extensions,invoke`, `extensionList` entries |
| **Controller patch** | Init-container installs the plugin binary into the controller pod |
| **RoleTemplate + AccessBindings** | Who may request which elevated role |
| **`approval-sentinel` Application** | Shared app context so the approval-gate UI can call the proxy extension |

```text
                    ┌─────────────────────────────────────────┐
                    │  Already installed (upstream)           │
                    │  ephemeral UI + backend + controller    │
                    └─────────────────────────────────────────┘
                                      │
          ┌───────────────────────────┼───────────────────────────┐
          ▼                           ▼                           ▼
   plugin image +             approval-gate-api             UI extension.tar.gz
   controller patch           Helm chart                    + Argo CD extensionList
          │                           │                           │
          └───────────────────────────┴───────────────────────────┘
                    Argo CD: proxy.extension + RBAC + cm
```

---

## 1. Build custom container images

Build from the **`approval-gate/`** directory (same layout as [argocd-ephemeral-access](https://github.com/argoproj-labs/argocd-ephemeral-access): root `Dockerfile` + `plugin.Dockerfile`).

### Approval-gate API

```bash
cd approval-gate
docker build -f Dockerfile -t <registry>/approval-gate-api:<tag> .
```

- Dockerfile: `approval-gate/Dockerfile` (mirrors ephemeral-access [Dockerfile](https://github.com/argoproj-labs/argocd-ephemeral-access/blob/main/Dockerfile))
- Distroless non-root image; listens on **8090**
- Source: `approval-gate/cmd/api` (+ `pkg/`)

Lab tag: `jit-approval/approval-gate-api:local`

### Approval plugin

```bash
cd approval-gate
docker build -f plugin.Dockerfile -t <registry>/approval-plugin:<tag> .
```

- Dockerfile: `approval-gate/plugin.Dockerfile` (named like ephemeral-access [plugin.Dockerfile](https://github.com/argoproj-labs/argocd-ephemeral-access/blob/main/plugin.Dockerfile); builds our Go plugin onto the upstream plugin base image)
- Base: `quay.io/argoprojlabs/argocd-ephemeral-access-plugin:v1.1.0`
- Builds `./cmd/plugin` → binary named `plugin` (layout expected by the installer)
- Source: `approval-gate/cmd/plugin` (+ `pkg/`)

Lab tag: `jit-approval/approval-plugin:local`

Or from `approval-gate/`: `make docker-build`

Load images into the cluster (Kind: `kind load docker-image …`; elsewhere: push to your registry and set pull secrets if needed).

> **Note:** approval-gate does **not** ship CRDs. It uses ephemeral-access `AccessRequest`, `AccessBinding`, and `RoleTemplate`.

---

## 2. Build and host the UI extension tarball

Argo CD’s `argocd-extension-installer` downloads a tarball + checksum file.

```bash
cd approval-gate/ui
npm ci
npm run build
# produces extension.tar (webpack packs dist/resources)
# or from approval-gate/: make build-ui
```

Publish as:

| File | Notes |
|------|--------|
| `extension.tar.gz` | Copy/rename `extension.tar` → `extension.tar.gz` (lab does this) |
| `extension_checksums.txt` | `sha256sum extension.tar.gz` → `<hash>  extension.tar.gz` |

UI layout mirrors [argocd-ephemeral-access/ui](https://github.com/argoproj-labs/argocd-ephemeral-access/tree/main/ui) (`src/component`, `src/config`, `src/models`).

**Lab:** files land in `lab/assets/approval-gate/`, served by compose service `lab-assets` on **http://host.docker.internal:8099**.

**Production:** host on HTTPS (GitHub Releases, JFrog generic, etc.). Reference overlay: `charts-or-manifests/production/argocd-values.yaml`.

Extension name must be **`approval-gate`** (`EXTENSION=approval-gate`) so routes are `/extensions/approval-gate/…`.

---

## 3. Patch the ephemeral-access controller to load the plugin

Upstream controller does not ship this plugin. Apply a strategic merge patch (lab file: `charts-or-manifests/demo/controller-plugin-patch.yaml`):

```bash
kubectl -n argocd-ephemeral-access patch deploy/controller --type strategic \
  --patch-file charts-or-manifests/demo/controller-plugin-patch.yaml
```

What it adds:

| Piece | Detail |
|-------|--------|
| Init container `plugin-installer` | Image = your **approval-plugin**; writes binary under `/tmp/plugin/` |
| Volume `plugins` | `emptyDir` shared by init + controller |
| Env `EPHEMERAL_PLUGIN_PATH` | `/tmp/plugin/plugin` on the controller container |
| Env `PLUGIN_PATH` | `/workspace/plugin` on the installer (upstream convention) |

Replace `jit-approval/approval-plugin:local` with your registry image when not using Kind.

Optional timing ConfigMaps (lab: `charts-or-manifests/demo/ephemeral-config.yaml`):

| ConfigMap | Keys (lab defaults) |
|-----------|---------------------|
| `controller-cm` | `controller.requeue.interval=15s`, `controller.request.timeout=30m` |
| `backend-cm` | `backend.defaultAccessDuration=2m` |

Restart/roll the controller after patching so the plugin is picked up.

---

## 4. Install the approval-gate API (Helm chart)

Chart: `charts-or-manifests/approval-gate/`

```bash
helm upgrade --install approval-gate charts-or-manifests/approval-gate \
  --namespace argocd-ephemeral-access \
  --wait
```

Override `image`, `imagePullSecrets`, `approverGroupTemplate`, and `globalApproverGroup` via `values.yaml` or `--set` as needed.

How the template maps AppProjects → AD groups, plus a full prerequisites checklist: [approver-group-template.md](./approver-group-template.md).

### Resources created (`templates/all.yaml`)

| Kind | Name | Role |
|------|------|------|
| **ServiceAccount** | `approval-gate-api` | Pod identity |
| **ClusterRole** | `approval-gate-api` | `accessrequests`: get/list/watch/update/patch; `applications`: get/list (resolve project when `status.targetProject` is empty) |
| **ClusterRoleBinding** | `approval-gate-api` | Binds SA → ClusterRole |
| **Deployment** | `approval-gate-api` | Runs API image; env `PORT`, `APPROVER_GROUP_TEMPLATE`, `GLOBAL_APPROVER_GROUP`; probes on `/healthz` |
| **Service** | `approval-gate-api` | ClusterIP on port **8090** (configurable) |

Default values (`charts-or-manifests/approval-gate/values.yaml`):

```yaml
namespace: argocd-ephemeral-access
image: jit-approval/approval-gate-api:local
pullPolicy: IfNotPresent
port: 8090
approverGroupTemplate: "argocdaz-am-%s-admin"   # %s = AppProject name
globalApproverGroup: "argocdaz-sre-admin"       # optional; empty disables
```

Approval authorization (list / approve / deny):

- Caller must be in the per-project group from `approverGroupTemplate`, **or**
- Caller must be in `globalApproverGroup` (env `GLOBAL_APPROVER_GROUP`) when set.

In-cluster DNS used by Argo CD proxy:

`http://approval-gate-api.argocd-ephemeral-access.svc.cluster.local:8090`

### API surface (proxied as `/extensions/approval-gate/…`)

| Method | Path | Action |
|--------|------|--------|
| `GET` | `/healthz` | Liveness/readiness |
| `GET` | `/accessrequests?status=…` | List (filtered to caller’s approver group) |
| `POST` | `/accessrequests/{ns}/{name}/approve` | Set `jit-approval.io/approved-by` (+ decision annotations) |
| `POST` | `/accessrequests/{ns}/{name}/deny` | Set `jit-approval.io/denied-by` |

Annotations the API writes / plugin reads:

| Annotation | Meaning |
|------------|---------|
| `jit-approval.io/approved-by` | Approver username |
| `jit-approval.io/denied-by` | Denier username |
| `jit-approval.io/decision-at` | RFC3339 timestamp |
| `jit-approval.io/decision-message` | Optional message |

---

## 5. Argo CD configuration deltas

Merge into your Argo CD Helm values (lab full file: `charts-or-manifests/argocd-values.yaml`; production overlay: `charts-or-manifests/production/argocd-values.yaml`).

### 5.1 Enable proxy extensions

```yaml
configs:
  params:
    server.enable.proxy.extension: "true"
```

### 5.2 Wire backend proxies (`argocd-cm`)

```yaml
configs:
  cm:
    extension.config.ephemeral: |
      services:
      - url: http://backend.argocd-ephemeral-access.svc.cluster.local
    extension.config.approval-gate: |
      services:
      - url: http://approval-gate-api.argocd-ephemeral-access.svc.cluster.local:8090
```

### 5.3 RBAC — who may invoke which extension

Developers need **ephemeral**; project admins and global SRE approvers need **ephemeral** + **approval-gate**.

```csv
p, role:<dev>, extensions, invoke, ephemeral, allow
p, role:<admin>, extensions, invoke, ephemeral, allow
p, role:<admin>, extensions, invoke, approval-gate, allow
p, role:<sre>, extensions, invoke, ephemeral, allow
p, role:<sre>, extensions, invoke, approval-gate, allow
```

Also grant admins/SRE read access to the sentinel Application/project used as proxy context (lab: `lab/approval-sentinel`):

```csv
p, role:<admin>, applications, get, lab/approval-sentinel, allow
p, role:<admin>, projects, get, lab, allow
p, role:<sre>, applications, get, lab/approval-sentinel, allow
p, role:<sre>, projects, get, lab, allow
```

Wire the same SRE group into the approval-gate API as `globalApproverGroup` / `GLOBAL_APPROVER_GROUP` so list/approve/deny allow cross-project decisions.

OIDC/LDAP groups must appear in `scopes` (lab: `scopes: '[groups, email]'`) so `Argocd-User-Groups` reaches the API.

### 5.4 UI extensions (`server.extensions.extensionList`)

Two installers:

**A. Upstream ephemeral-access UI** (Permission button):

```yaml
- name: extension-ephemeral-access
  env:
    - name: EXTENSION_URL
      value: https://github.com/argoproj-labs/argocd-ephemeral-access/releases/download/v1.1.0/extension.tar.gz
    - name: EXTENSION_CHECKSUM_URL
      value: https://github.com/argoproj-labs/argocd-ephemeral-access/releases/download/v1.1.0/extension_checksums.txt
    - name: EXTENSION_JS_VARS   # optional banner / default role
      value: |
        {
          "EPHEMERAL_ACCESS_DEFAULT_TARGET_ROLE": "elevated-admin",
          "EPHEMERAL_ACCESS_MAIN_BANNER": "Request time-limited elevated access. A project admin must approve via the approval-gate extension."
        }
```

**B. Approval-gate UI** (this repo):

```yaml
- name: extension-approval-gate
  env:
    - name: EXTENSION
      value: approval-gate
    - name: EXTENSION_URL
      value: <https-url-to>/extension.tar.gz
    - name: EXTENSION_CHECKSUM_URL
      value: <https-url-to>/extension_checksums.txt
```

Lab uses `http://host.docker.internal:8099/approval-gate/…`. Production uses a published URL (see production overlay).

Ensure `server.extensions.enabled: true`.

---

## 6. RoleTemplate and AccessBindings

Without these, developers cannot request elevated roles. Lab example: `charts-or-manifests/demo/ephemeral-bindings.yaml`.

| Resource | Purpose |
|----------|---------|
| **RoleTemplate** `elevated-admin` | Policies patched into AppProject after grant |
| **AccessBinding** per AppProject | `subjects` = developer groups; `if` = project name; `roleTemplateRef` → `elevated-admin` |

Apply into the ephemeral-access namespace (usually `argocd-ephemeral-access`):

```bash
kubectl apply -f charts-or-manifests/demo/ephemeral-bindings.yaml
```

Adapt `subjects`, `if`, and policies to your org’s groups and AppProjects.

---

## 7. Approval-sentinel Application (proxy context)

The approval-gate UI is a **system** extension. Argo CD’s proxy still requires application/project headers. The UI sends:

```text
Argocd-Application-Name: argocd:approval-sentinel
Argocd-Project-Name: lab
```

So every approver must be allowed to `get` that Application (see RBAC above). Lab creates:

| Object | File |
|--------|------|
| AppProject `lab` | `charts-or-manifests/demo/projects.yaml` |
| Application `approval-sentinel` | `charts-or-manifests/demo/applications.yaml` |

In non-lab clusters, create an equivalent shared Application/project (or change the UI headers and matching RBAC).

---

## 8. Recommended install order (existing cluster)

1. Confirm ephemeral-access `backend` + `controller` are healthy.
2. Build/push **approval-plugin** and **approval-gate-api** images.
3. Build/host **UI** `extension.tar.gz` + checksums.
4. Patch **controller** with the plugin (and optional timing ConfigMaps).
5. Helm-install **approval-gate** chart into `argocd-ephemeral-access`.
6. Apply **RoleTemplate** / **AccessBindings**.
7. Ensure **approval-sentinel** (or equivalent) + admin RBAC exist.
8. Merge Argo CD values: `proxy.extension`, `extension.config.*`, RBAC, `extensionList`.
9. Roll `argocd-server` (and wait for extension-installer sidecars to fetch tarballs).
10. Smoke-test: developer Request Access → admin Approve in **approval-gate**.

Lab one-shot: `lab/install-k8s.sh` performs these steps against Kind.

---

## 9. Source / chart map

| Path | What it is |
|------|------------|
| `approval-gate/Dockerfile` | API image (distroless) |
| `approval-gate/plugin.Dockerfile` | Plugin image (upstream plugin base + binary) |
| `approval-gate/cmd/api` | Go approval-gate API |
| `approval-gate/cmd/plugin` | Go approval plugin |
| `approval-gate/pkg/annotations` | Shared AccessRequest annotation keys |
| `approval-gate/ui/` | React system extension → `extension.tar` |
| `charts-or-manifests/approval-gate/` | Helm chart for the API |
| `charts-or-manifests/demo/controller-plugin-patch.yaml` | Controller plugin wiring |
| `charts-or-manifests/demo/ephemeral-config.yaml` | Lab requeue / TTL ConfigMaps |
| `charts-or-manifests/demo/ephemeral-bindings.yaml` | RoleTemplate + AccessBindings |
| `charts-or-manifests/argocd-values.yaml` | Full lab Argo CD values |
| `charts-or-manifests/production/` | Production-oriented overlays + placeholders |

---

## 10. Verification checklist

- [ ] `kubectl -n argocd-ephemeral-access get deploy controller` — init container `plugin-installer` present; `EPHEMERAL_PLUGIN_PATH` set
- [ ] `kubectl -n argocd-ephemeral-access get deploy,svc approval-gate-api` — Ready; `/healthz` OK
- [ ] Argo CD UI shows **Permission** (ephemeral) and **approval-gate** system extension
- [ ] Developer Request Access → `AccessRequest` status **`requested`** (plugin Pending)
- [ ] Matching project admin sees the request; other projects’ admins do not
- [ ] Approve → annotations set → status **`granted`**; Deny → **`denied`**
- [ ] After TTL, access revoked / status **`expired`**

Observe traffic in the lab with `lab/observe-approval-flow.sh`.

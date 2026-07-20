# Approval-gate

SRE approval gate for [argocd-ephemeral-access](https://github.com/argoproj-labs/argocd-ephemeral-access). Developers still request elevated access from Argo CD; the grant is blocked until an SRE approves in the approval-gate UI.

Upstream ephemeral-access is **not** forked. This project adds:

| Piece | What it does |
|-------|----------------|
| **approval-plugin** | Grant plugin: returns *Pending* until an approve annotation exists |
| **approval-gate-api** | Lists AccessRequests; writes approve/deny annotations |
| **UI extension** | System-level Argo CD page for the SRE queue (`extension.tar.gz`) |

Sequence diagrams: [approval-gate-flow.md](./approval-gate-flow.md).  
Existing ephemeral-access lab: [MIGRATE-EXISTING-EPHEMERAL.md](./MIGRATE-EXISTING-EPHEMERAL.md).

---

## How it works

```text
Developer → Request Access → AccessRequest created
                ↓
         Grant plugin → Pending (no approve annotation)
                ↓
SRE → approval-gate UI → API sets jit-approval.io/approved-by
                ↓
         Grant plugin → Granted → elevated RBAC applied
```

Annotations written by the API:

| Annotation | Meaning |
|------------|---------|
| `jit-approval.io/approved-by` | Approver identity; plugin treats request as granted |
| `jit-approval.io/denied-by` | Denial recorded |
| `jit-approval.io/decision-at` | Decision timestamp |
| `jit-approval.io/decision-message` | Optional message |

Default approver OIDC group (hardcoded in API/plugin messages): `argocdaz-am-sre-admin`. Change in `approval-gate/api/main.go` (and UI copy) to match your IdP before production.

---

## Artifacts to publish

| Artifact | Type | Typical registry |
|----------|------|------------------|
| `approval-plugin:<tag>` | Docker image | JFrog Docker repo |
| `approval-gate-api:<tag>` | Docker image | JFrog Docker repo |
| `extension.tar.gz` | Generic file | JFrog **generic** repo (not Docker) |

Also keep using Quay for upstream images (`argocd-ephemeral-access`, `argocd-extension-installer`).

### Build

From repo root:

```bash
export REG=artifactory.example.com/docker-local
export TAG=0.1.0

docker build -f approval-gate/plugin/Dockerfile -t "${REG}/approval-plugin:${TAG}" .
docker build -f approval-gate/api/Dockerfile   -t "${REG}/approval-gate-api:${TAG}" .
docker push "${REG}/approval-plugin:${TAG}"
docker push "${REG}/approval-gate-api:${TAG}"
```

UI tarball:

```bash
cd approval-gate/ui
npm ci && npm run build && gzip -kf extension.tar
# outputs: extension.tar.gz  (optional: sha256sum → extension_checksums.txt)
```

### Upload `extension.tar.gz` to JFrog (generic)

```bash
export JFROG=https://artifactory.example.com/artifactory
export GENERIC_REPO=generic-local
export TAG=0.1.0

curl -u "${JFROG_USER}:${JFROG_TOKEN}" \
  -T extension.tar.gz \
  "${JFROG}/${GENERIC_REPO}/approval-gate/${TAG}/extension.tar.gz"

# optional checksum file
curl -u "${JFROG_USER}:${JFROG_TOKEN}" \
  -T extension_checksums.txt \
  "${JFROG}/${GENERIC_REPO}/approval-gate/${TAG}/extension_checksums.txt"
```

Public URL used by the Argo CD initContainer:

```text
https://artifactory.example.com/artifactory/generic-local/approval-gate/0.1.0/extension.tar.gz
```

---

## Deploy the API

Namespace: usually `argocd-ephemeral-access` (same as ephemeral-access).

```bash
# Private Docker registry (images only — not the UI tarball)
kubectl -n argocd-ephemeral-access create secret docker-registry jfrog-docker-pull \
  --docker-server=artifactory.example.com \
  --docker-username=... --docker-password=...

helm upgrade --install approval-gate ./charts-or-manifests/approval-gate \
  -n argocd-ephemeral-access \
  --set image=artifactory.example.com/docker-local/approval-gate-api:0.1.0 \
  --set imagePullSecrets[0].name=jfrog-docker-pull
```

Chart creates ServiceAccount, ClusterRole/Binding (AccessRequest get/list/watch/update/patch), Deployment, and Service on port **8090**.

Point the ephemeral-access **controller** Grant plugin initContainer at your `approval-plugin` image, then roll the controller so the binary is reinstalled under `/tmp/plugin`. Production overlay example: `charts-or-manifests/production/jit-ephemeral-access-values.yaml`.

---

## Wire Argo CD

Merge with your existing Argo CD Helm values. Reference: `charts-or-manifests/production/argocd-values.yaml`.

### 1. Enable proxy extensions

```yaml
configs:
  params:
    server.enable.proxy.extension: "true"
```

### 2. Proxy backends (`argocd-cm`)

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

### 3. RBAC

`email` in scopes is required so ephemeral-access can bind the username into AppProject `role.Groups`.

```yaml
configs:
  rbac:
    scopes: '[groups, email]'
    # Merge into existing policy.csv:
    # p, role:app-developer, extensions, invoke, ephemeral, allow
    # g, <dev-oidc-group>, role:app-developer
    # p, role:sre-admin, extensions, invoke, approval-gate, allow
    # p, role:sre-admin, extensions, invoke, ephemeral, allow
    # g, <sre-oidc-group>, role:sre-admin
```

### 4. UI extension (`argocd-server` initContainer)

Argo CD Helm `server.extensions.extensionList` adds an initContainer that downloads the tarball with `argocd-extension-installer`.

```yaml
server:
  extensions:
    enabled: true
    extensionList:
      - name: extension-approval-gate
        env:
          - name: EXTENSION
            value: approval-gate
          - name: EXTENSION_URL
            value: https://artifactory.example.com/artifactory/generic-local/approval-gate/0.1.0/extension.tar.gz
          - name: EXTENSION_CHECKSUM_URL
            value: https://artifactory.example.com/artifactory/generic-local/approval-gate/0.1.0/extension_checksums.txt
```

Roll `argocd-server` after changing extensions / ConfigMaps / RBAC.

---

## Private JFrog: authenticate the extension initContainer

Docker `imagePullSecrets` do **not** authenticate the UI tarball download. The installer uses HTTP(S) to `EXTENSION_URL`.

### Recommended today

Allow the cluster to read that generic path without credentials (anonymous read, or network/IP allowlist for the node/pod CIDR). Then `EXTENSION_URL` alone is enough.

### Authenticated download

Stock `quay.io/argoprojlabs/argocd-extension-installer` releases do not document auth env vars yet. [PR #21](https://github.com/argoproj-labs/argocd-extension-installer/pull/21) adds:

| Env var | Value |
|---------|--------|
| `EXTENSION_PROXY_USERNAME` | JFrog username / service account |
| `EXTENSION_PROXY_TOKEN` | Access token (prefer over password) |

When you have an installer image that includes those vars:

```bash
kubectl -n argocd create secret generic jfrog-extension-pull \
  --from-literal=username='svc-argocd-ext' \
  --from-literal=token='<scoped-read-token>'
```

```yaml
- name: extension-approval-gate
  env:
    - name: EXTENSION
      value: approval-gate
    - name: EXTENSION_URL
      value: https://artifactory.example.com/artifactory/generic-local/approval-gate/0.1.0/extension.tar.gz
    - name: EXTENSION_PROXY_USERNAME
      valueFrom:
        secretKeyRef:
          name: jfrog-extension-pull
          key: username
    - name: EXTENSION_PROXY_TOKEN
      valueFrom:
        secretKeyRef:
          name: jfrog-extension-pull
          key: token
```

Do **not** put `user:token@` in `EXTENSION_URL` — the installer may log the full URL (`set -x`).

Ensure `argocd-server` pods can reach JFrog over the network.

---

## API surface (via Argo CD proxy)

Calls go through Argo CD as `/extensions/approval-gate/...` (UI uses that path). Backend routes:

| Method | Path | Who |
|--------|------|-----|
| `GET` | `/accessrequests` | List requests |
| `POST` | `/accessrequests/{namespace}/{name}/approve` | Approver group |
| `POST` | `/accessrequests/{namespace}/{name}/deny` | Approver group |
| `GET` | `/healthz` | Probe |

Approve/deny require the caller’s groups (from Argo CD headers) to include the configured approver group.

---

## Smoke test

1. Developer: app → **Permission** → request elevated role → AccessRequest stays pending.
2. SRE: sidebar **approval-gate** → **Approve**.
3. Developer: elevated actions work for `backend.defaultAccessDuration`.

---

## Checklist

- [ ] Push `approval-plugin` and `approval-gate-api` images  
- [ ] Upload `extension.tar.gz` (+ checksums) to JFrog generic  
- [ ] Controller uses approval-plugin image and was rolled  
- [ ] `approval-gate` Helm chart installed in `argocd-ephemeral-access`  
- [ ] Approver group in API matches IdP  
- [ ] `extension.config.approval-gate` proxy URL set  
- [ ] `scopes: '[groups, email]'`  
- [ ] RBAC `extensions, invoke, approval-gate` for SRE  
- [ ] `extensionList` points at JFrog URL; private repo auth or anonymous read configured  
- [ ] `argocd-server` rolled  

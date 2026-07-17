# Migrate approval-gate onto an existing ephemeral-access lab

Use this when **argocd-ephemeral-access is already installed** and you only need to add the approval-gate (plugin + API + UI).

## Docker images to port

| Image | Purpose | Namespace |
|-------|---------|-----------|
| `<registry>/approval-plugin:<tag>` | Grant/Revoke plugin (pending until SRE approves) | `argocd-ephemeral-access` (controller initContainer) |
| `<registry>/approval-gate-api:<tag>` | List / approve / deny AccessRequests | `argocd-ephemeral-access` |

**UI artifact (not a Docker image):** `extension.tar.gz` for approval-gate — install via Argo CD `extensionList`.

**Do not re-port** (already present on the target lab):

- `quay.io/argoprojlabs/argocd-ephemeral-access`
- `quay.io/argoprojlabs/argocd-extension-installer`

### Build & push

From repo root:

```bash
export REG=<your-registry>   # e.g. artifactory.example.com/docker-local
export TAG=0.1.0

docker build -f approval-gate/plugin/Dockerfile -t "${REG}/approval-plugin:${TAG}" .
docker build -f approval-gate/api/Dockerfile   -t "${REG}/approval-gate-api:${TAG}" .
docker push "${REG}/approval-plugin:${TAG}"
docker push "${REG}/approval-gate-api:${TAG}"
```

UI tarball:

```bash
cd approval-gate/ui && npm ci && npm run build && gzip -kf extension.tar
# upload extension.tar.gz (+ optional checksums) to Artifactory / release assets
```

---

## Namespace: `argocd-ephemeral-access`

### 1. Point the controller at the approval plugin

Replace the existing Grant plugin installer initContainer image with:

```text
<registry>/approval-plugin:<tag>
```

Restart/roll the **controller** so the initContainer reinstalls the binary into `/tmp/plugin`.

### 2. Deploy the approval-gate API

```bash
helm upgrade --install approval-gate ./charts-or-manifests/approval-gate \
  -n argocd-ephemeral-access \
  --set image=<registry>/approval-gate-api:<tag>
```

This creates:

- Deployment + Service `approval-gate-api` (port **8090**)
- ServiceAccount + ClusterRole/Binding for AccessRequest get/list/watch/update/patch

Add `imagePullSecrets` if the registry is private.

### 3. RoleTemplate policies (Argo CD 3.x)

Ensure elevated RoleTemplates use fine-grained delete:

```text
applications, delete/*/Pod/*/*, <project>/<app>, allow
```

not `delete/*/Pod/*`. Align subjects with your IdP groups / AppProjects.

### 4. Approver group in the API

The API currently requires OIDC group `argocdaz-am-sre-admin` (see `approval-gate/api/main.go`). Change that constant (or rebuild) to match your lab’s SRE group before deploying.

---

## Namespace: `argocd`

### 1. Enable proxy extensions

```yaml
# configs.params / argocd-cmd-params-cm
server.enable.proxy.extension: "true"
```

### 2. Proxy backends (`argocd-cm`)

Keep ephemeral; **add** approval-gate (adjust Service DNS if needed):

```yaml
extension.config.ephemeral: |
  services:
  - url: http://backend.argocd-ephemeral-access.svc.cluster.local

extension.config.approval-gate: |
  services:
  - url: http://approval-gate-api.argocd-ephemeral-access.svc.cluster.local:8090
```

### 3. RBAC (`argocd-rbac-cm`) — required

```yaml
scopes: '[groups, email]'
```

`email` is required because ephemeral-access binds the **username/email** into AppProject `role.Groups`, while JWT `sub` is a UUID. Without `email` in scopes, the Permission UI can show elevation but pod delete / elevated actions stay denied.

Merge into `policy.csv` (use your IdP groups):

```csv
# Requesters
p, role:app-developer, extensions, invoke, ephemeral, allow
g, <your-dev-oidc-group>, role:app-developer

# Approvers
p, role:sre-admin, extensions, invoke, approval-gate, allow
p, role:sre-admin, extensions, invoke, ephemeral, allow
g, <your-sre-oidc-group>, role:sre-admin
```

### 4. UI extension (`argocd-server`)

```yaml
server:
  extensions:
    enabled: true
    extensionList:
      # ephemeral UI — keep whatever you already use
      - name: extension-approval-gate
        env:
          - name: EXTENSION
            value: approval-gate
          - name: EXTENSION_URL
            value: https://<artifactory-or-release>/.../extension.tar.gz
          - name: SKIP_CHECKSUM_VALIDATION
            value: "true"
          # or EXTENSION_CHECKSUM_URL
```

Roll `argocd-server` after changing extensions / cm / rbac.

### 5. OIDC

- ID token must include **groups** and **email**
- Approver group must match API + `policy.csv`

---

## Smoke test

1. Developer: app → **Permission** → request elevated role → AccessRequest stays pending.
2. SRE: sidebar **approval-gate** → **Approve**.
3. Developer: elevated actions work (e.g. delete Pod) for `backend.defaultAccessDuration`.

---

## Checklist

- [ ] Push `approval-plugin` + `approval-gate-api` images  
- [ ] Publish approval-gate `extension.tar.gz`  
- [ ] Controller plugin image swapped + rolled  
- [ ] `approval-gate` Helm chart installed in `argocd-ephemeral-access`  
- [ ] RoleTemplate delete policy is `delete/*/Pod/*/*`  
- [ ] Approver group in API matches lab IdP  
- [ ] `extension.config.approval-gate` proxy URL set  
- [ ] `scopes: '[groups, email]'`  
- [ ] RBAC `extensions, invoke, approval-gate` for SRE  
- [ ] approval-gate UI in `extensionList` + server rolled  

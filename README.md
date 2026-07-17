# approval-gate

Adds **SRE approval** in front of [argocd-ephemeral-access](https://github.com/argoproj-labs/argocd-ephemeral-access) elevation grants.

For a cluster where ephemeral-access is **already installed**, follow:

**[docs/MIGRATE-EXISTING-EPHEMERAL.md](docs/MIGRATE-EXISTING-EPHEMERAL.md)**

## Layout

```
approval-gate/
  plugin/     # Grant/Revoke plugin (pending until approved)
  api/        # List / approve / deny AccessRequests
  ui/         # Argo CD system-level UI extension source
charts-or-manifests/
  approval-gate/          # Helm chart: API only (for existing ephemeral installs)
  argocd-values.yaml      # Reference Argo CD values (OIDC/RBAC/extensions)
  production/             # JFrog / production-oriented overlays
docs/
  MIGRATE-EXISTING-EPHEMERAL.md
```

## Build

```bash
# Images (from repo root)
docker build -f approval-gate/plugin/Dockerfile -t <registry>/approval-plugin:0.1.0 .
docker build -f approval-gate/api/Dockerfile   -t <registry>/approval-gate-api:0.1.0 .

# UI extension tarball
cd approval-gate/ui && npm ci && npm run build && gzip -kf extension.tar
```

## Install API (existing ephemeral-access)

```bash
helm upgrade --install approval-gate ./charts-or-manifests/approval-gate \
  -n argocd-ephemeral-access \
  --set image=<registry>/approval-gate-api:0.1.0
```

Then wire Argo CD proxy/RBAC/UI per the migration doc.

## Important Argo CD settings

| Setting | Why |
|---------|-----|
| `scopes: '[groups, email]'` | Ephemeral binds username/email into AppProject `role.Groups` |
| `extensions, invoke, approval-gate` | SRE can call the approval API via proxy |
| RoleTemplate `delete/*/Pod/*/*` | Argo CD 3.x fine-grained pod delete |

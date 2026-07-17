# Production / lab overlays

For installing approval-gate onto a cluster that **already has** ephemeral-access, use:

**[../../docs/MIGRATE-EXISTING-EPHEMERAL.md](../../docs/MIGRATE-EXISTING-EPHEMERAL.md)**

This folder holds reference values only:

| File | Use |
|------|-----|
| `argocd-values.yaml` | Argo CD deltas: proxy extensions, RBAC scopes, `extensionList` |
| `jit-ephemeral-access-values.yaml` | Image/plugin pointers if you also manage the ephemeral stack |

Allowed image registries (typical lab policy):

- Your JFrog Docker repo (custom `approval-plugin`, `approval-gate-api`)
- `quay.io/argoproj/*`
- `quay.io/argoprojlabs/*`

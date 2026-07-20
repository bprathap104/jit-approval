# Argo CD: extension vs plugin

This document explains the difference between an **Argo CD extension** and a **plugin**, and how both appear in the JIT approval stack (ephemeral-access + approval-gate).

Related: [architecture-components.md](./architecture-components.md), [approval-gate/README.md](../approval-gate/README.md).

---

## Short answer

| Term | What it is | Runs where | Speaks to |
|------|------------|------------|-----------|
| **Extension** | UI (and optional HTTP backend) that adds pages/buttons inside the Argo CD web UI | Browser JS inside `argocd-server`; backend via Argo CD’s **extension proxy** | Users (HTTP `/extensions/<name>/…`) |
| **Plugin** | Go binary that customizes **controller** behavior for ephemeral-access | Sidecar/init into the ephemeral-access **controller** pod | Controller only (HashiCorp **go-plugin** RPC, not HTTP) |

They are unrelated mechanisms. An extension is a **UI/API product surface**; a plugin is a **controller hook**.

---

## Extension (Argo CD)

### Purpose

Extend the **Argo CD UI** (and often a companion HTTP API) without forking Argo CD itself.

### Pieces

1. **UI tarball** — webpack bundle installed by `argocd-extension-installer` into `argocd-server` (`server.extensions.extensionList`).
2. **Optional backend** — any HTTP service; Argo CD reverse-proxies it when `server.enable.proxy.extension` is true.
3. **RBAC** — `extensions,invoke,<name>` in `policy.csv` controls who may call the proxied API.

### Request path

```text
Browser → argocd-server (/extensions/<name>/…)
              │
              │  injects Argocd-Username, Argocd-User-Groups, …
              ▼
         backend Service (in-cluster)
```

### Types used in this repo

| Extension | Registration | Audience |
|-----------|--------------|----------|
| **ephemeral** | Application toolbar / status panel (`registerTopBarActionMenuExt`, etc.) | Developers requesting elevation |
| **approval-gate** | System-level page (`registerSystemLevelExtension`) | Project admins / SRE approving requests |

Artifacts: `ui/extension.tar` (or `.tar.gz`) + checksums. Config: `extension.config.<name>` → backend URL.

### What an extension is **not**

- Not a Kubernetes controller webhook.
- Not loaded by the ephemeral-access controller.
- Not involved in `GrantAccess` / AppProject RBAC patching directly (the UI/API only create CRs or annotations; the controller does the rest).

---

## Plugin (ephemeral-access controller)

### Purpose

Customize how the **ephemeral-access controller** decides whether to grant, deny, or keep pending elevated access when reconciling an `AccessRequest`.

Ephemeral-access defines a Go plugin interface (`GrantAccess` / `RevokeAccess`). Implementations are compiled as a separate binary and loaded at runtime via [HashiCorp go-plugin](https://github.com/hashicorp/go-plugin).

### Pieces

1. **Plugin binary** — e.g. this repo’s `cmd/plugin` built into `plugin.Dockerfile`.
2. **Controller patch** — init container copies the binary to a shared volume; `EPHEMERAL_PLUGIN_PATH` points the controller at it.
3. **No Argo CD UI involvement** — the plugin never sees browser traffic.

### Request path

```text
AccessRequest reconcile
        │
        ▼
ephemeral-access controller
        │  go-plugin RPC
        ▼
approval-gate plugin → Pending | Granted | Denied
```

### What a plugin is **not**

- Not an Argo CD UI extension (no `/extensions/…` route).
- Not installed via `extensionList` / `argocd-extension-installer`.
- Not authenticated with OIDC; it trusts the controller process only.

Upstream docs/examples: [argocd-ephemeral-access plugins](https://github.com/argoproj-labs/argocd-ephemeral-access#plugins) and `examples/plugin/`.

---

## Side-by-side

| | **Extension** | **Plugin** (ephemeral-access) |
|--|---------------|-------------------------------|
| Primary user | Human in the browser | Controller process |
| Language / package | JS/TS (React) + optional HTTP API | Go binary |
| Install | `argocd-server` init (`extensionList`) | Controller init + volume mount |
| Protocol | HTTPS to Argo CD, then proxy to backend | go-plugin (local RPC) |
| AuthZ | Argo CD RBAC + identity headers | None (in-process trust) |
| Failure mode | UI/API unavailable; CRs may still exist | Grants may proceed without gating (or controller fails) if misconfigured |
| This repo | `approval-gate/ui` + `cmd/api` | `approval-gate/cmd/plugin` |

---

## How they work together here

```text
┌─ Extension path ─────────────────────────────────────────────┐
│  ephemeral UI  →  ephemeral backend  →  creates AccessRequest │
│  approval-gate UI  →  approval-gate API  →  annotations       │
└──────────────────────────────────────────────────────────────┘
                              │
                              ▼
┌─ Plugin path ────────────────────────────────────────────────┐
│  controller reads AccessRequest + annotations                │
│  approval-gate plugin returns Pending / Granted / Denied     │
│  controller patches AppProject RBAC on Granted               │
└──────────────────────────────────────────────────────────────┘
```

Without the **plugin**, valid requests can be granted automatically.  
Without the **approval-gate extension** (UI + API), admins have no in-UI way to set the annotations the plugin waits for.

---

## Naming trap

In conversation people say “the approval-gate plugin” and “the approval-gate extension” for two different deliverables in the same folder (`approval-gate/`):

| Phrase | Means |
|--------|--------|
| approval-gate **extension** | UI tarball (+ often the proxied API) |
| approval-gate **plugin** | Go binary in the ephemeral controller |
| approval-gate **API** | HTTP service behind the extension proxy |

Prefer the table above when writing docs or tickets to avoid mixing them up.

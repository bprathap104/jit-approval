import React, { useCallback, useEffect, useState } from "react";
import {
  AccessRequestView,
  approveRequest,
  denyRequest,
  listAccessRequests,
} from "../api/client";

const styles: Record<string, React.CSSProperties> = {
  page: {
    padding: "24px 32px",
    fontFamily: "Helvetica, Arial, sans-serif",
    color: "#363636",
  },
  title: { fontSize: 22, fontWeight: 600, marginBottom: 8 },
  subtitle: { fontSize: 14, color: "#6b6b6b", marginBottom: 20 },
  toolbar: { display: "flex", gap: 12, marginBottom: 16, alignItems: "center" },
  select: { padding: "6px 10px", fontSize: 13 },
  button: {
    padding: "6px 14px",
    fontSize: 13,
    cursor: "pointer",
    border: "1px solid #ccc",
    borderRadius: 4,
    background: "#fff",
  },
  approve: { background: "#18be52", color: "#fff", border: "none" },
  deny: { background: "#e96d76", color: "#fff", border: "none" },
  table: {
    width: "100%",
    borderCollapse: "collapse",
    fontSize: 13,
  },
  th: {
    textAlign: "left",
    borderBottom: "2px solid #ddd",
    padding: "8px 10px",
    background: "#f7f7f7",
  },
  td: {
    borderBottom: "1px solid #eee",
    padding: "8px 10px",
    verticalAlign: "middle",
  },
  error: { color: "#e96d76", marginBottom: 12 },
  notice: {
    color: "#1a7f37",
    background: "#e6f6eb",
    border: "1px solid #b7e0c2",
    borderRadius: 4,
    padding: "8px 12px",
    marginBottom: 12,
    fontSize: 13,
  },
  empty: { color: "#6b6b6b", padding: 24 },
  badge: {
    display: "inline-block",
    padding: "2px 8px",
    borderRadius: 3,
    fontSize: 12,
    fontWeight: 600,
  },
};

function statusColor(state: string): string {
  switch (state) {
    case "requested":
      return "#f4c430";
    case "granted":
      return "#18be52";
    case "denied":
      return "#e96d76";
    case "expired":
    case "timeout":
      return "#999";
    default:
      return "#6b6b6b";
  }
}

function isPendingDecision(item: AccessRequestView): boolean {
  const undecided = !item.approvedBy && !item.deniedBy;
  return (
    undecided &&
    (item.requestState === "requested" || item.requestState === "initiated")
  );
}

export const ApprovalGatePage: React.FC = () => {
  const [items, setItems] = useState<AccessRequestView[]>([]);
  const [status, setStatus] = useState("requested");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setError(null);
    try {
      const data = await listAccessRequests(status || undefined);
      setItems(data);
    } catch (e: any) {
      setError(e?.message || String(e));
    } finally {
      setLoading(false);
    }
  }, [status]);

  useEffect(() => {
    load();
    const id = window.setInterval(load, 15000);
    return () => window.clearInterval(id);
  }, [load]);

  const applyDecision = async (
    item: AccessRequestView,
    action: "approve" | "deny"
  ) => {
    const key = `${item.namespace}/${item.name}`;
    setBusyKey(key);
    setError(null);
    setNotice(null);
    try {
      const updated =
        action === "approve"
          ? await approveRequest(item.namespace, item.name)
          : await denyRequest(item.namespace, item.name);

      setNotice(
        action === "approve"
          ? `Approved ${item.applicationName} for ${item.username}. Waiting for controller to grant.`
          : `Denied ${item.applicationName} for ${item.username}.`
      );

      // Keep the user on this page. Switch filter to "all" so the row remains
      // visible (state may still be "requested" until the plugin grants).
      if (status !== "") {
        setStatus("");
      } else {
        setItems((prev) => {
          const others = prev.filter(
            (i) =>
              !(i.namespace === updated.namespace && i.name === updated.name)
          );
          return [updated, ...others];
        });
        await load();
      }
    } catch (e: any) {
      setError(e?.message || String(e));
    } finally {
      setBusyKey(null);
    }
  };

  return (
    <div style={styles.page}>
      <div style={styles.title}>approval-gate</div>
      <div style={styles.subtitle}>
        Review ephemeral AccessRequests across Argo CD applications and projects.
        Approvals are recorded for the Grant plugin (argocdaz-am-sre-admin only).
      </div>

      <div style={styles.toolbar}>
        <label>
          Status{" "}
          <select
            style={styles.select}
            value={status}
            onChange={(e) => {
              setNotice(null);
              setStatus(e.target.value);
            }}
          >
            <option value="requested">requested</option>
            <option value="granted">granted</option>
            <option value="denied">denied</option>
            <option value="">all</option>
          </select>
        </label>
        <button
          type="button"
          style={styles.button}
          onClick={() => {
            setNotice(null);
            void load();
          }}
          disabled={loading}
        >
          {loading ? "Refreshing…" : "Refresh"}
        </button>
      </div>

      {error && <div style={styles.error}>{error}</div>}
      {notice && <div style={styles.notice}>{notice}</div>}

      {!loading && items.length === 0 && (
        <div style={styles.empty}>No AccessRequests found for this filter.</div>
      )}

      {items.length > 0 && (
        <table style={styles.table}>
          <thead>
            <tr>
              <th style={styles.th}>Project</th>
              <th style={styles.th}>Application</th>
              <th style={styles.th}>Requester</th>
              <th style={styles.th}>Role</th>
              <th style={styles.th}>State</th>
              <th style={styles.th}>Created</th>
              <th style={styles.th}>Actions</th>
            </tr>
          </thead>
          <tbody>
            {items.map((item) => {
              const key = `${item.namespace}/${item.name}`;
              const canDecide = isPendingDecision(item);
              return (
                <tr key={key}>
                  <td style={styles.td}>{item.targetProject || "—"}</td>
                  <td style={styles.td}>
                    {item.applicationNamespace}/{item.applicationName}
                  </td>
                  <td style={styles.td}>{item.username}</td>
                  <td style={styles.td}>
                    {item.roleFriendlyName || item.roleTemplate}
                  </td>
                  <td style={styles.td}>
                    <span
                      style={{
                        ...styles.badge,
                        background: statusColor(item.requestState),
                        color: "#fff",
                      }}
                    >
                      {item.requestState || "unknown"}
                    </span>
                  </td>
                  <td style={styles.td}>{item.createdAt}</td>
                  <td style={styles.td}>
                    {canDecide ? (
                      <>
                        <button
                          type="button"
                          style={{ ...styles.button, ...styles.approve, marginRight: 8 }}
                          disabled={busyKey === key}
                          onClick={(e) => {
                            e.preventDefault();
                            e.stopPropagation();
                            void applyDecision(item, "approve");
                          }}
                        >
                          Approve
                        </button>
                        <button
                          type="button"
                          style={{ ...styles.button, ...styles.deny }}
                          disabled={busyKey === key}
                          onClick={(e) => {
                            e.preventDefault();
                            e.stopPropagation();
                            void applyDecision(item, "deny");
                          }}
                        >
                          Deny
                        </button>
                      </>
                    ) : (
                      <span>
                        {item.approvedBy
                          ? `approved by ${item.approvedBy}`
                          : item.deniedBy
                            ? `denied by ${item.deniedBy}`
                            : "—"}
                      </span>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </div>
  );
};

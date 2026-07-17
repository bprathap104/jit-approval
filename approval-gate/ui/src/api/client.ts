export type AccessRequestView = {
  name: string;
  namespace: string;
  username: string;
  userId?: string;
  applicationName: string;
  applicationNamespace: string;
  targetProject: string;
  roleTemplate: string;
  roleFriendlyName?: string;
  requestState: string;
  createdAt: string;
  approvedBy?: string;
  deniedBy?: string;
  decisionMessage?: string;
};

// Proxy extension requires application context headers. Use the lab sentinel app.
const PROXY_HEADERS = {
  "Content-Type": "application/json",
  "Argocd-Application-Name": "argocd:app1-demo",
  "Argocd-Project-Name": "app1",
};

async function readError(res: Response): Promise<string> {
  const text = await res.text();
  try {
    const j = JSON.parse(text);
    return j.message || j.error || text;
  } catch {
    return text || res.statusText;
  }
}

export async function listAccessRequests(
  status?: string
): Promise<AccessRequestView[]> {
  const q = status ? `?status=${encodeURIComponent(status)}` : "";
  const res = await fetch(`/extensions/approval-gate/accessrequests${q}`, {
    headers: PROXY_HEADERS,
    credentials: "same-origin",
  });
  if (!res.ok) {
    throw new Error(await readError(res));
  }
  return res.json();
}

export async function approveRequest(
  namespace: string,
  name: string,
  message?: string
): Promise<AccessRequestView> {
  const res = await fetch(
    `/extensions/approval-gate/accessrequests/${namespace}/${name}/approve`,
    {
      method: "POST",
      headers: PROXY_HEADERS,
      credentials: "same-origin",
      body: JSON.stringify({ message: message || "" }),
    }
  );
  if (!res.ok) {
    throw new Error(await readError(res));
  }
  return res.json();
}

export async function denyRequest(
  namespace: string,
  name: string,
  message?: string
): Promise<AccessRequestView> {
  const res = await fetch(
    `/extensions/approval-gate/accessrequests/${namespace}/${name}/deny`,
    {
      method: "POST",
      headers: PROXY_HEADERS,
      credentials: "same-origin",
      body: JSON.stringify({ message: message || "" }),
    }
  );
  if (!res.ok) {
    throw new Error(await readError(res));
  }
  return res.json();
}

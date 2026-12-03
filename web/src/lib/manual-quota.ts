import { api, enc, credentialOwner } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import { startUsageRefresh, type UsageRefresh } from "./usage-windows";

/** The server coalesces both surfaces and all clients for 30 seconds. No user task is started. */
export async function queryAGYQuota(machine?: string, launcher?: string, manager?: string): Promise<void> {
  const owner = credentialOwner();
  const q = [...(machine ? [`machine=${enc(machine)}`] : []), ...(launcher ? [`launcher=${enc(launcher)}`] : [])].join("&");
  await api(`/launchers/health/quota/check?${q}`, { method: "POST", timeout: 180_000, headers: manager ? { [MANAGER_HEADER]: manager } : undefined });
  if (credentialOwner() !== owner) throw new DOMException("Superseded", "AbortError");
  // The native query already collected this launcher. Read back the hub, without starting unrelated collectors.
  const { current, take, end } = startUsageRefresh(owner);
  try {
    const reading = await api<UsageRefresh>("/usage/windows", { cache: "no-store" });
    if (!current()) throw new DOMException("Superseded", "AbortError");
    take(reading);
  } finally { end(); }
}

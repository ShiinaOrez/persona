import { useEffect, useRef, useState } from "react";
import { t } from "../i18n";
import { Button } from "./atoms";

export function QuotaRecheckButton({ onCheck }: { onCheck: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [cooling, setCooling] = useState(false);
  const [status, setStatus] = useState<"done" | "failed">();
  const until = useRef(0);
  useEffect(() => {
    if (!cooling) return;
    const timer = setTimeout(() => setCooling(false), Math.max(0, until.current - Date.now()));
    return () => clearTimeout(timer);
  }, [cooling]);
  const check = async () => {
    if (Date.now() < until.current) return;
    until.current = Infinity;
    setBusy(true); setStatus(undefined);
    try { await onCheck(); setStatus("done"); }
    catch (error) { setStatus(error instanceof DOMException && error.name === "AbortError" ? undefined : "failed"); }
    finally { until.current = Date.now() + 30_000; setBusy(false); setCooling(true); }
  };
  return <div data-quota-recheck className="min-w-0">
    <Button size="sm" tone="quiet" className="touch-hit" icon="retry" disabled={busy || cooling} onClick={() => void check()}>{t(busy ? "ui-modelpanel.quota_checking" : "ui-modelpanel.quota_check_now")}</Button>
    {status && <span role="status" className="block text-submeta text-ink-3">{t(status === "done" ? "ui-modelpanel.quota_check_done" : "ui-modelpanel.quota_check_failed")}</span>}
  </div>;
}

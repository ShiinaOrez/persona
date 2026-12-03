import { Suspense } from "react";
import { t } from "../../i18n";
import { lazyPage } from "../../lib/lazy-page";
import { cx, Spinner } from "../../ui/atoms";
import { OverlayBoundary } from "../LazyOverlay";

export interface SSHSetupInput {
  ssh_host: string;
  name?: string;
  id?: string;
}

export interface SSHSetupActions {
  test: (host: string, signal: AbortSignal) => Promise<unknown>;
  add: (input: SSHSetupInput, signal: AbortSignal) => Promise<unknown>;
  errorText: (error: unknown) => string;
  onAdded: () => void;
  ownerName?: string;
}

const SSHSetupForm = lazyPage(() => import("./SSHSetupForm").then((m) => m.SSHSetupForm));

export function SSHSetup({ open, onToggle, className, ...actions }: SSHSetupActions & {
  open: boolean;
  onToggle: (open: boolean) => void;
  className?: string;
}) {
  return (
    <details className={cx("rounded-control bg-inset px-3", className)} open={open} onToggle={(e) => onToggle(e.currentTarget.open)}>
      <summary className="min-h-11 cursor-pointer content-center rounded-control text-label font-medium text-ink">
        {t("machines-ssh.advanced")}
      </summary>
      {open && (
        <OverlayBoundary open={open} onClose={() => onToggle(false)}>
          <Suspense fallback={<div className="pb-3" role="status" aria-label={t("machines-ssh.loading")}><Spinner /></div>}>
            <SSHSetupForm {...actions} />
          </Suspense>
        </OverlayBoundary>
      )}
    </details>
  );
}

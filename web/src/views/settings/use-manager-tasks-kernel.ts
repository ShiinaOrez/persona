// Probes whether another assistant (named by `?manager=` on a deep link) has `tasks_kernel` enabled,
// so `settings/persona#repositories` only redirects to `task-workspace#repositories` for managers that run it.
import { useEffect, useState, useSyncExternalStore } from "react";
import { api, credentialOwner, isAbort, subscribeCredentialOwner } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";

export type ManagerTasksKernelState = boolean | "loading";

export function useOtherManagerTasksKernel(manager: string | undefined): ManagerTasksKernelState {
  const credential = useSyncExternalStore(subscribeCredentialOwner, credentialOwner, credentialOwner);
  const [answer, setAnswer] = useState<{
    manager: string | undefined;
    credential: string;
    enabled: boolean;
  } | null>(null);

  useEffect(() => {
    if (!manager) return;
    const controller = new AbortController();
    let disposed = false;
    void api<{ manager?: string; tasks_kernel?: boolean }>("/assistant", {
      headers: { [MANAGER_HEADER]: manager },
      signal: controller.signal,
    }).then(
      (profile) => {
        if (!disposed && !controller.signal.aborted) {
          setAnswer({ manager, credential, enabled: profile.manager === manager && profile.tasks_kernel === true });
        }
      },
      (error) => {
        if (disposed || controller.signal.aborted || isAbort(error)) return;
        setAnswer({ manager, credential, enabled: false });
      },
    );
    return () => {
      disposed = true;
      controller.abort();
    };
  }, [manager, credential]);

  if (!manager) return false;
  if (answer && answer.manager === manager && answer.credential === credential) return answer.enabled;
  return "loading";
}

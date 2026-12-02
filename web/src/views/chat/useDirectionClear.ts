import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { api, ApiError, errorText, READ_TIMEOUT_MS } from "../../lib/api";
import { conversationDeletionScope } from "../../lib/conversation-deleted";
import { uuid } from "../../lib/format";
import { mainActionScope } from "../../lib/main-clear";
import { askConfirm } from "../../lib/node-ask";
import { opDelay } from "../../lib/ops";
import { toast } from "../../ui/atoms";

export const DIRECTION_CLEAR_FEATURE = "assistant_direction_clear";

type ClearRequest = { machine_id: string; operation_id: string; expected_epoch: number; confirmation_token?: string };
export type DirectionClearReceipt = { epoch: number; history: string; clear_floor_seq: number; clear_floor_at: string };
type ClearResult = Partial<DirectionClearReceipt> & { operation_id: string; phase: string };

// An interrupted transport can leave a durable operation behind. The next press checks that same attempt.
const attempts = new Map<string, { request: ClearRequest; running: boolean }>();
const POLL_LIMIT_MS = 60_000;

export function useDirectionClear(mid: string, sid: string, enabled: boolean, history: string | undefined,
  onCleared: (receipt: DirectionClearReceipt) => void, onRefresh: () => void) {
  const key = JSON.stringify([conversationDeletionScope(), mid, sid]);
  const [ready, setReady] = useState<{ scope: string; epoch?: number }>();
  const [busy, setBusy] = useState<string>();
  const [refresh, setRefresh] = useState(0);
  const eligibility = JSON.stringify([key, history, refresh]);
  const current = useRef({ key, enabled, onCleared, onRefresh });
  current.current = { key, enabled, onCleared, onRefresh };
  useEffect(() => {
    if (!enabled) return;
    const ctl = new AbortController();
    void import("../../lib/conversation-switch").then(({ conversationSwitchState }) =>
      conversationSwitchState({ machine_id: mid, session_id: sid }, ctl.signal)).then((state) => {
        if (ctl.signal.aborted) return;
        const epoch = state.direction_clear === true && Number.isSafeInteger(state.epoch) && state.epoch > 0 ? state.epoch : undefined;
        setReady({ scope: eligibility, epoch });
      }, () => { if (!ctl.signal.aborted) setReady({ scope: eligibility }); });
    return () => ctl.abort();
  }, [mid, sid, enabled, eligibility]);
  const epoch = enabled && ready?.scope === eligibility ? ready.epoch : undefined;

  const clear = async (): Promise<boolean> => {
    if (epoch === undefined) return false;
    let attempt = attempts.get(key);
    if (attempt?.running) return false;
    attempt ??= { running: false, request: { machine_id: mid, operation_id: uuid(), expected_epoch: epoch } };
    const { request } = attempt;
    attempt.running = true;
    attempts.set(key, attempt);
    setBusy(key);
    const scope = mainActionScope();
    const here = () => scope.current() && scope.samePage() && current.current.key === key && current.current.enabled;
    const refreshChat = (refreshTranscript = true) => {
      if (!here()) return;
      setRefresh((n) => n + 1);
      if (refreshTranscript) current.current.onRefresh();
    };
    const notify = (message: string, tone: "ok" | "error" | "info") => { if (here()) toast(message, tone); };
    const until = Date.now() + POLL_LIMIT_MS;
    try {
      const { conversationAPIPath } = await import("../../lib/conversation-switch");
      for (let poll = 1; scope.current(); poll++) {
        try {
          let status = 0;
          const result = await api<ClearResult>(`${conversationAPIPath({ session_id: sid })}/clear`, {
            method: "POST", json: request, timeout: READ_TIMEOUT_MS, isAuthContextCurrent: scope.current,
            onResponse: (_headers, code) => { status = code; },
          });
          if (!scope.current()) return false;
          if (result.operation_id !== request.operation_id) throw new Error(t("assistant-assistantchat.direction_clear_check"));
          if (status === 202 && Date.now() < until) {
            await new Promise<void>((resolve) => setTimeout(resolve, opDelay(poll)));
            continue;
          }
          const { phase, epoch, history, clear_floor_seq, clear_floor_at } = result;
          if (status !== 200 || phase !== "accepted" || typeof epoch !== "number" || !history ||
              typeof clear_floor_seq !== "number" || !Number.isFinite(Date.parse(clear_floor_at ?? ""))) {
            throw new Error(t("assistant-assistantchat.direction_clear_check"));
          }
          attempts.delete(key);
          onCleared({ epoch, history, clear_floor_seq, clear_floor_at: clear_floor_at! });
          refreshChat(false);
          notify(t("assistant-assistantchat.direction_clear_done"), "ok");
          return true;
        } catch (e) {
          if (!(e instanceof ApiError) || e.status !== 409) throw e;
          const state = e.body.state as { status?: string; turn_id?: string; expires_at?: string } | undefined;
          if (e.code === "segment_confirmation_required" && typeof e.body.confirmation_token === "string" &&
              state?.turn_id && Number.isFinite(Date.parse(state.expires_at ?? "")) && !request.confirmation_token) {
            if (!here() || !await askConfirm(t("assistant-assistantchat.direction_clear_confirm_title"),
              t("assistant-assistantchat.direction_clear_confirm_body", { turn: state.turn_id }),
              t("assistant-assistantchat.direction_clear_confirm")) || !here()) {
              attempts.delete(key);
              return false;
            }
            request.confirmation_token = e.body.confirmation_token;
            continue;
          }
          attempts.delete(key);
          refreshChat();
          const turn = state?.status === "working" && state.turn_id
            ? " " + t("assistant-assistantchat.direction_clear_current_turn", { turn: state.turn_id }) : "";
          switch (e.code) {
            case "segment_confirmation_expired":
              notify(t("assistant-assistantchat.direction_clear_expired") + turn, "error");
              break;
            case "segment_turn_changed":
              notify(t("assistant-assistantchat.direction_clear_turn_changed") + turn, "error");
              break;
            case "segment_interaction_pending":
              notify(t("assistant-assistantchat.direction_clear_pending"), "error");
              break;
            default:
              notify(t("assistant-assistantchat.clear_failed", { error: typeof e.body.message === "string" ? e.body.message : errorText(e) }), "error");
          }
          return false;
        }
      }
    } catch (e) {
      if (e instanceof ApiError && e.status >= 400 && e.status < 500) attempts.delete(key);
      notify(t("assistant-assistantchat.clear_failed", { error: errorText(e) }), "error");
    } finally {
      attempt.running = false;
      if (current.current.key === key) setBusy(undefined);
    }
    return false;
  };
  return { available: epoch !== undefined, checking: enabled && ready?.scope !== eligibility, busy: busy === key, clear };
}

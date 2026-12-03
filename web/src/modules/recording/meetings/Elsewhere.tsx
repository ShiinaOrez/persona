// Meetings recorded on another device (docs/web/web.md "Meetings", Recorded elsewhere): while the Meetings page is open
// and shown, it asks the hub every 30 seconds which meetings some device records now (`GET /api/v1/recordings?now=1`;
// the hub decides, recordings_now.go) and shows each, its device and name, with Open; Start Meeting asks first while
// one records, so a meeting is not recorded twice by mistake. An older hub answers without `now`: nothing shows.
import { useEffect, useState } from "react";
import { t } from "../../../i18n";
import { api } from "../../../lib/api";
import { navigate } from "../../../lib/router";
import { Button, Dialog, useNow } from "../../../ui/atoms";
import { liveClock } from "./meeting-parts";

/** One meeting some device records now, as the hub lists it. */
export interface RecordingNow {
  id: string;
  name: string;
  device: string;
  started_at: string;
}

const EVERY_MS = 30_000;

/** The meetings recorded now on other devices than this page's own recording (`own`), read while the page shows. */
export function useRecordingsElsewhere(own: string | undefined): RecordingNow[] {
  const [list, setList] = useState<RecordingNow[]>([]);
  useEffect(() => {
    let alive = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = () => {
      clearTimeout(timer);
      if (document.visibilityState === "visible") {
        api<{ now?: unknown }>("/recordings", { query: { now: "1" } }).then(
          (r) => alive && setList(Array.isArray(r.now) ? (r.now as RecordingNow[]).filter((x) => x && typeof x.id === "string") : []),
          () => {},
        );
      }
      timer = setTimeout(read, EVERY_MS);
    };
    read();
    const shown = () => document.visibilityState === "visible" && read();
    document.addEventListener("visibilitychange", shown);
    return () => {
      alive = false;
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", shown);
    };
  }, []);
  return own ? list.filter((x) => x.id !== own) : list;
}

/** A device's name as a recording's detail says it. */
export function deviceName(device: string): string {
  return device === "watch" ? t("recording.device_watch") : device === "computer" ? t("recording.meet_device_computer") : t("recording.device_phone");
}

export function ElsewhereRows({ list }: { list: RecordingNow[] }) {
  const now = useNow(1000);
  if (!list.length) return null;
  return (
    <section data-testid="meeting-elsewhere" className="flex flex-col gap-2">
      {list.map((r) => {
        const since = Date.parse(r.started_at);
        return (
          <div key={r.id} className="flex items-center gap-2.5 rounded-card bg-surface px-3 py-2.5 text-meta shadow-card">
            <span className="size-2 shrink-0 rounded-full bg-red" />
            <span className="min-w-0 flex-1 truncate">
              <span className="font-semibold text-ink">{t("recording.meet_now_on", { device: deviceName(r.device) })}</span>
              <span className="text-ink-2"> · {r.name}</span>
              {Number.isFinite(since) && <span className="tabular-nums text-ink-3"> · {liveClock(now - since)}</span>}
            </span>
            <Button tone="secondary" testId="meeting-elsewhere-open" onClick={() => navigate(`/kb/recordings/${r.id}`)}>
              {t("recording.meet_now_open")}
            </Button>
          </div>
        );
      })}
    </section>
  );
}

/** Asks before recording here while `other` records on another device. */
export function ElsewhereConfirm({ other, onClose, onStart }: { other: RecordingNow | null; onClose: () => void; onStart: () => void }) {
  const device = other ? deviceName(other.device) : "";
  return (
    <Dialog
      open={Boolean(other)}
      onClose={onClose}
      title={t("recording.meet_now_confirm_title", { device })}
      width={420}
      footer={
        <>
          <Button tone="quiet" onClick={onClose}>{t("recording.meet_cancel")}</Button>
          <Button tone="primary" testId="meeting-elsewhere-start" onClick={onStart}>{t("recording.meet_now_start_anyway")}</Button>
        </>
      }
    >
      <p className="text-meta leading-relaxed text-ink">{t("recording.meet_now_confirm_body", { device, name: other?.name ?? "" })}</p>
    </Dialog>
  );
}

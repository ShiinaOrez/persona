// The shell's live panel for a meeting recorded in this browser (core/ShellSlots.tsx `shell.live`, docs/web/web.md
// "Meetings"): away from the Meetings page, the sidebar's foot (and a strip over a narrow screen's page, a button on the
// folded rail) says the meeting records, with Pause and Back to Meeting; the page has the rest. Mounted wherever the
// recording module's code is loaded, it also starts finishing the meetings this browser kept and did not finish.
import { useEffect } from "react";
import type { ShellLivePlace } from "../../../core/module-host";
import { t } from "../../../i18n";
import { navigate, useRoute } from "../../../lib/router";
import { Button } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { finishKeptMeetings, pauseRecording } from "./recorder";
import { liveClock } from "./meeting-parts";
import { useRecording } from "./MeetingsPage";

export function LiveRecording({ place }: { place: ShellLivePlace }) {
  const rec = useRecording();
  const route = useRoute();
  // the module's code is in: a meeting this browser did not finish goes up now, on whichever page
  useEffect(() => void finishKeptMeetings(), []);
  if (!rec || (rec.phase !== "recording" && rec.phase !== "paused")) return null;
  if (route.name === "module" && route.base === "meetings") return null;
  const paused = rec.phase === "paused";
  const words = `${rec.title || t("recording.meet_meeting_now")} · ${paused ? t("recording.meet_paused") : t("recording.meet_recording_now")} ${liveClock(rec.seconds * 1000)}`;
  const back = () => navigate("/meetings");
  if (place === "rail") {
    return (
      <button type="button" data-testid="meeting-live" onClick={back} aria-label={words} title={words} className="mt-2 flex size-9 shrink-0 items-center justify-center rounded-full bg-red-tint text-red">
        <Icon name="mic" size={16} stroke={2} />
      </button>
    );
  }
  if (place === "top") {
    return (
      <button type="button" data-testid="meeting-live" onClick={back} className="flex h-9 shrink-0 items-center gap-2 bg-red-tint px-3 text-meta font-medium text-red">
        <span className="size-2 shrink-0 rounded-full bg-red" />
        <span className="min-w-0 truncate tabular-nums">{words}</span>
        <span className="ml-auto flex shrink-0 items-center gap-0.5">
          {t("recording.meet_back_to_meeting")}
          <Icon name="chevronRight" size={13} stroke={2.2} />
        </span>
      </button>
    );
  }
  return (
    <div role="group" aria-label={words} data-testid="meeting-live" className="mx-2.5 mb-2 flex shrink-0 flex-col gap-2 rounded-[12px] bg-surface p-2 pl-2.5 shadow-card">
      <div className="flex min-w-0 items-center gap-2 text-tree-row">
        <span className={paused ? "size-2 shrink-0 rounded-full bg-ink-3" : "size-2 shrink-0 rounded-full bg-red"} />
        <span className="min-w-0 truncate font-semibold text-ink">{rec.title || t("recording.meet_meeting_now")}</span>
        <span className="ml-auto shrink-0 text-ink-2 tabular-nums">{liveClock(rec.seconds * 1000)}</span>
      </div>
      <div className="flex items-center gap-1.5">
        <button
          type="button"
          aria-label={paused ? t("recording.meet_resume") : t("recording.meet_pause")}
          title={paused ? t("recording.meet_resume") : t("recording.meet_pause")}
          onClick={() => pauseRecording(!paused)}
          className="touch-hit flex size-7 shrink-0 items-center justify-center rounded-full text-ink-2 shadow-hairline hover:bg-hover hover:text-ink"
        >
          <Icon name={paused ? "play" : "pause"} size={13} stroke={2.2} />
        </button>
        <Button tone="secondary" size="sm" onClick={back} className="min-w-0 flex-1">
          <span className="truncate">{t("recording.meet_back_to_meeting")}</span>
        </Button>
      </div>
    </div>
  );
}

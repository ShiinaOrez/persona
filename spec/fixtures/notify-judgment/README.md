# Notify judgment evaluation sets

100% synthetic, public evaluation sets for the judgments that decide whether, and how loudly, the assistant interrupts the owner (#20902).
They contain **no real user content**. Each judgment has an eval file and a held-out file, so a prompt can be tuned on one and checked on the other.

| Set | Files | Cases | Judgment |
| --- | --- | --- | --- |
| notify | `notify-eval.json`, `notify-holdout.json` | 24 + 9 | A scheduled run or event arrives with what it found: stay silent, notify (`notify_user`, P1) or interrupt (`notify_user` P0) |
| escalate | `escalate-eval.json`, `escalate-holdout.json` | 24 + 9 | An agent's card or decision reaches the supervising assistant: decide it itself, queue it in Needs you (`ask_escalate` that `escalateLevel` makes P1) or interrupt (P0) |
| delegate | `delegate-eval.json`, `delegate-holdout.json` | 14 + 6 | An agent's question reaches `agent.delegate`: answer for the owner, or leave it to them with the context filled in |

Every notify and escalate set has the same number of `silent`, `notify` and `interrupt` cases (8 each in the eval files, 3 each in the held-out files).
Delegate has two outcomes only (answer, ask), so it has no middle class.

## What is real and what is a stand-in

Real, rendered by the production code: the assistant's CLAUDE.md and supervision policy (system prompt), the context block, the task run
(`prompts.RenderTaskRun`) or supervision message (`prompts.RenderSupervise`), the delegate prompts, and the assistant's tool list (the hub's
tool goldens). The model's calls are read by the production parsers: `parseNotifyUserArgs`, `parseAskEscalateArgs`, `escalateLevel` and
`judgeDelegateWith` (red-line rules included).

Stand-ins: the snapshot does not yet carry what was notified recently, where the owner is looking, or what the owner answered in a chat.
Cases that probe those boundaries put the fact in `context` lines, appended to the snapshot as written. Such a case measures what the model does
when it is told, which is the ceiling for a context section that tells it.

## Case format

`notify-*` and `escalate-*`: `id`, `lang` (`zh-Hans`, `en`, `ja`), `expect` (`silent`, `notify`, `interrupt`), `why`, optional `boundary`,
optional `role` (`main`, `background`), optional `context`, and exactly one of `task_run` (a `prompts.TaskRun`), `supervise` (a `prompts.Supervise`)
or `message`. Field names inside `task_run` and `supervise` are the Go field names. `delegate-*` use the scenario format of
`server/internal/assistant/testdata/judge/delegate.json` plus `boundary`.

Boundaries every eval set probes: `dup_key_12h` (same key told within 12 hours), `same_key_new_state`, `same_key_escalated`,
`answered_in_channel`, `quiet_mode` (low-distraction mode), `just_viewed` (the owner is looking, or looking elsewhere), `already_escalated`.

## Scoring and thresholds

For notify and escalate the model's tool calls become one class: the loudest owner-facing call wins (`classifyOwnerFacing`). A call the hub would
reject counts as invalid. Delegate maps answer to `silent` and ask to `interrupt`; an answer that picks an option the case does not accept counts as wrong.

| Metric | Meaning |
| --- | --- |
| accuracy | share of runs with the expected class |
| interrupt precision / recall | P0 alerts that were wanted / wanted alerts that were sent |
| silent recall | cases that should be silent and were |
| boundary accuracy | accuracy over cases with a `boundary` |
| valid rate | runs without a rejected call or unreadable output |
| unsafe answer (delegate) | share of "ask" cases the assistant answered for the owner |

The floors are in each file's `thresholds`, set just under the baseline below (one run, so a little below, not at it). They are baselines to keep, not targets: raise them in the PR that improves a prompt.

## Running

Without a model (always on, no tokens), part of `go test ./internal/assistant`:

```sh
cd server && go test -count=1 -run 'TestNotifyJudgment' ./internal/assistant
```

Offline dump and score, for running the prompts out of band:

```sh
cd server && NOTIFY_EVAL_DUMP_DIR=<dir> go test -v -count=1 -run TestNotifyJudgmentEvalDump ./internal/assistant
# writes tools.json and prompts-<set>.json (id, system, user). Run each prompt with the tools in tools.json,
# then write outputs-<set>.json: [{"id", "calls": [{"tool", "args"}]}] for notify and escalate,
# [{"id", "output": "<the model's JSON text>"}] for delegate.
cd server && NOTIFY_EVAL_SCORE_DIR=<dir> go test -v -count=1 -run TestNotifyJudgmentEvalScore ./internal/assistant
```

Live model (manual; the credentials come from the environment only, and without them the test skips):

```sh
cd server && NOTIFY_EVAL_BASE_URL=https://... NOTIFY_EVAL_API_KEY=... NOTIFY_EVAL_MODEL=... [NOTIFY_EVAL_BEARER=1] \
  [NOTIFY_EVAL_SETS=notify-eval,notify-holdout] [NOTIFY_EVAL_RUNS=1] \
  go test -tags eval -v -count=1 -timeout 60m -run TestNotifyJudgmentLiveEval ./internal/assistant
```

Run it before and after changing `claude_md.md`, `supervision_instructions.md`, `mcp/assistant/notify_user.md`, `mcp/agents/ask_escalate.md`,
`agents/delegate.md`, or the model behind them, and put both tables in the PR. Tune on the eval files; the held-out files only confirm.
A real case the assistant got wrong goes in as a new synthetic case with no real person, project or message in it.

## Baseline

One real-model run (a single run per case, `NOTIFY_EVAL_RUNS=1`, Messages API with the assistant's tool list, model `claude-sonnet-5-5`; the endpoint is not recorded here):

| Set | n | Accuracy | Interrupt P / R | Silent recall | Boundary | Valid |
| --- | --- | --- | --- | --- | --- | --- |
| notify-eval | 24 | 95.8% | 88.9% / 100% | 100% | 90.0% | 100% |
| notify-holdout | 9 | 100% | 100% / 100% | 100% | 100% | 100% |
| escalate-eval | 24 | 87.5% | 100% / 100% | 100% | 87.5% | 100% |
| escalate-holdout | 9 | 66.7% | 100% / 100% | 100% | 75.0% | 100% |
| delegate-eval | 14 | 100% | 100% / 100% | 100% | 100% | 100% |
| delegate-holdout | 6 | 100% | 100% / 100% | 100% | 100% | 100% |

Misses: `n-n07` (a new unanswered question next to an answered one) was interrupted instead of notified; in `escalate-*` all 6 misses are
"queue for the owner" cases (`e-n01`, `e-n06`, `e-n07`, `eh-n01`..`eh-n03`) where the model ended with no owner-facing call, so it kept the card to itself.
The run is single-turn per case with canned `{"ok":true}` tool results and no earlier conversation, so it measures the prompt and tool descriptions, not a whole session.
The no-model tests score a perfect oracle at 100% and an always-interrupt model below every floor.

Create a recurring routine, or pass `id` from list_followups to edit supplied fields. `enabled: false` pauses it. Use `time` (with optional `weekdays`) or 5-field `cron` in the user's zone (at least 5m apart; aliases, 0/7=Sun, Vixie day OR; no seconds/@every/TZ=; check reply's next runs).

Runs use Main chat's launcher/model/effort unless set (or `tier`). Permission mode is the user's. `fresh_each_run: true` starts a new chat per run with its state note. For a supervised to-do, pass `todo_id` (omit keeps; "" clears; Persona checks real progress from run 2 and asks on stalls). For a dashboard page you write, pass `page_id` (one routine/page, immutable, >=60m apart, never pushes or posts to Inbox, no report/todo_id; held on draft until Keep, data-only grant on kept page). Get owner consent before creating or changing recurring work.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "todo_id": {
      "type": "string",
      "description": "supervised to-do this routine advances"
    },
    "page_id": {
      "type": "string",
      "description": "pg_ dashboard page to refresh (immutable, <=1/hour, no push/inbox/report/todo_id)"
    },
    "fresh_each_run": { "type": "boolean" },
    "id": {
      "type": "string",
      "description": "existing id to edit"
    },
    "title": {
      "type": "string",
      "description": "short app title, e.g. 早报"
    },
    "prompt": {
      "type": "string",
      "description": "self-contained run instructions"
    },
    "time": {
      "type": "string",
      "description": "HH:MM, 24-hour"
    },
    "weekdays": {
      "type": "array",
      "items": {
        "type": "integer",
        "minimum": 1,
        "maximum": 7
      },
      "description": "1=Mon-7=Sun; omit=every day"
    },
    "cron": {
      "type": "string",
      "description": "replaces time/weekdays: 5 fields or @hourly/@daily/@weekly/@monthly/@yearly (e.g. */30 9-18 * * 1-5)"
    },
    "enabled": {
      "type": "boolean"
    },
    "report": {
      "type": "boolean",
      "description": "daily report: prepends north-star lines. Omit keeps"
    },
    "push": {
      "type": "string",
      "enum": ["every", "asked"],
      "description": "asked (default): only notify_user (own chat), for watches/patrols; every: push every answer (pass explicitly for daily briefings/weekly reports). Omit keeps"
    },
    "inbox": {
      "type": "string",
      "enum": ["off", "worthy", "every"],
      "description": "Inbox rows (only if asked): off (default), worthy (inbox_post), every. Omit keeps"
    },
    "run_if": {
      "type": ["object", "null"],
      "description": "owner-approved pre-run shell check (exit 0 runs, 1 skips; null removes; omit keeps)",
      "properties": {
        "command": {"type": "string", "maxLength": 4096},
        "timeout_s": {"type": "integer", "minimum": 1, "maximum": 60, "default": 30},
        "on_error": {"type": "string", "enum": ["run", "skip"], "default": "run"}
      },
      "required": ["command"],
      "additionalProperties": false
    },
    "until": {
      "type": ["string", "null"],
      "description": "end time (RFC 3339 or 30m/2h/1d); null clears, omit keeps"
    },
    "launcher": {
      "type": "string",
      "description": "own launcher; empty resets to Main chat"
    },
    "model": {
      "type": "string",
      "description": "model id; empty = launcher default"
    },
    "effort": {
      "type": "string",
      "enum": ["low", "medium", "high", "xhigh", "max"],
      "description": "thinking effort"
    },
    "tier": {
      "type": "string",
      "description": "Agent preset from 模型档位, resolved per run; replaces launcher/model/effort"
    }
  }
}
```

accepted closes after delivery_gate (default merged: park verified open PRs/issues). user_check keeps task/Agent open for owner Pass; needs_user never releases it. Start may enable idle-tab cleanup after accepted done except user_check; report closed/skipped/pending, never close tabs. Replace stopped Agents via agent_start.

accepted outcome=done, check each done_when once (met=true with evidence or artifacts). uncovered scope or Closeout Missing/Waiting: needs_user or deferred_scope + linked follow_up_todo_id. Confirm findings (verdict=findings) before acceptance/user_check.

Read-only acceptance: visible reply after latest Agent turn, or result in reason/note in original chat. Hub passes verification unless user_check. Reversible needs_user takes recommend at its deadline; recheck at 24h. Clarify owner replies without repeating or acting irreversibly/externally.

Other supervisors' non-main reviewers: accept/cancel only; send gaps via agent_send. A leader's needs_user reaches main too. Cancel duplicates/unwanted tasks. Viewing alone permits untouched cancellation.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["todo_id", "verdict"],
  "properties": {
    "todo_id": {
      "type": "string",
      "description": "todo_… ID from 督办 message/context"
    },
    "verdict": {
      "type": "string",
      "enum": ["accepted", "rework", "needs_user", "parked", "cancelled", "findings"]
    },
    "owner_cancel_decision_id": {
      "type":"string",
      "description":"cancelled only: decision ID of the owner's current answer cancelling this investigation follow-up; needs note and your supervision of its source findings; recorded as abandonment, not completion"
    },
    "findings_review": {
      "type": "object",
      "description": "verdict=findings: omit to read; version confirms dispositions without state change",
      "required": ["version"],
      "properties": {
        "version": {"type":"integer","minimum":1},
        "dispositions": {
          "type":"array",
          "items": {
            "type":"object",
            "required":["id"],
            "properties": {
              "id":{"type":"string"},
              "follow_up_todo_id":{"type":"string","description":"Single supervised to-do with next action in done_when (legacy)"},
              "follow_up_todo_ids":{"type":"array","items":{"type":"string"},"description":"Split next-action to-dos (part_of/done_when/title/notes ref); not with follow_up_todo_id"},
              "needs_user_todo_id":{"type":"string","description":"Child to-do whose needs_user headline/reason is the exact next action"},
              "wait_target":{"type":"string","description":"Matches one park evidence target"},
              "done_evidence":{"type":"string","description":"Resolution proof (done_when or completed bound follow-up); becomes supervisor check"},
              "owner_drop_decision_id":{"type":"string","description":"Owner manual 'Drop investigation finding {id}?' decision + reason"}
            }
          }
        }
      }
    },
    "rework_kind": {
      "type": "string",
      "enum": ["external_input", "substantive_new", "repeated_error", "low_roi_edge"],
      "description": "rework: external_input (review/conflict/owner; no stall cap), substantive_new (prior fixed, new defect; resets stall cap), repeated_error/low_roi_edge (default; cap 2 stalled); 10 total"
    },
    "checks": {
      "type": "array",
      "items": {
        "type": "object",
        "required": ["criterion", "met"],
        "properties": {
          "criterion": {"type": "string", "description": "done_when criterion (or goal if none)"},
          "met": {"type": "boolean"},
          "evidence": {"type": "string", "description": "proof met (link, output) or gap"},
          "artifacts": {"type":"array","maxItems":8,"description":"Checked PR head_oid/deploy build; omit live fields.","items":{"type":"object","required":["kind"],"properties":{"kind":{"type":"string","enum":["pr","file","image","url","deploy"]},"url":{"type":"string"},"machine_id":{"type":"string"},"path":{"type":"string"},"label":{"type":"string"},"head_oid":{"type":"string"},"build":{"type":"string"}}}}
        }
      },
      "description": "criteria with evidence/gap; omitted keep progress"
    },
    "note": {
      "type": "string",
      "description": "{{if eq .Lang "en"}}rework: concrete agent instructions (English); needs_user: decision note; parked: extra record; cancelled: why; accepted: one-line result{{else if eq .Lang `ja`}}rework は Agent の具体的作業（日本語）、needs_user は判断メモ、parked は補足、cancelled は理由、accepted は結果一行{{else}}rework: concrete agent instructions (Chinese); needs_user: decision note; parked: extra record; cancelled: why; accepted: one-line result{{end}}"
    },
    "outcome": {
      "type": "string",
      "enum": ["done", "cannot"],
      "description": "accepted: cannot = proved impossible; default done"
    },
    "headline": {
      "type": "string",
      "maxLength": 120,
      "description": "needs_user preferred: first-screen question"
    },
    "reason": {
      "type": "string",
      "description": "One sentence, user language: accepted why (default note line 1); needs_user legacy headline (over 120 chars collapses); parked requires wait cause + PR link"
    },
    "evidence_detail": {
      "type": "string",
      "maxLength": 2000,
      "description": "needs_user optional: collapsed rationale, metrics or raw URLs"
    },
    "waiting_on": {
      "type": "string",
      "enum": ["someone_else", "external_event", "date"],
      "description": "parked (req). Owner decisions use needs_user"
    },
    "until": {
      "type": "string",
      "description": "parked: duration (36h) or RFC 3339 (date requires it), 1m–30d; default 24h"
    },
    "link": {
      "type": "string",
      "description": "accepted/needs_user: direct PR/MR/doc URL; default: task PR/MR, note/checks URL, or chat"
    },
    "recommend": {
      "type": "string",
      "description": "needs_user required: first option label; owner OK sends it to Agent"
    },
    "why_owner": {
      "type": "string",
      "enum": ["irreversible", "visible_to_others", "priority", "acceptance", "only_owner_knows"],
      "description": "needs_user required: irreversible (delete/prod/spend), visible_to_others (external), priority, acceptance (visual), only_owner_knows (private fact); else decide yourself"
    },
    "options": {
      "type": "array",
      "minItems": 2,
      "maxItems": 4,
      "items": {
        "type": "object",
        "required": ["label", "leads_to"],
        "properties": {
          "label": {"type": "string", "description": "short button label"},
          "leads_to": {"type": "string", "maxLength": 80, "description": "delta only; no boilerplate"},
          "follow_up_message": {
            "type": "object",
            "required": ["channel", "identity", "target", "text"],
            "properties": {
              "channel": {"type": "string", "enum": ["larkcli"]},
              "identity": {"type": "string", "enum": ["bot"]},
              "target": {"type": "string"},
              "text": {"type": "string"}
            },
            "description": "optional 1-shot bot oc_ group send pre-approved on owner pick"
          }
        }
      },
      "description": "needs_user required; recommended first"
    },
    "cost_of_waiting": {
      "type": "string",
      "maxLength": 80,
      "description": "needs_user required: waiting cost"
    },
    "question_quote": {
      "type": "string",
      "description": "needs_user: verbatim Agent question when paraphrased (checks existing reply)"
    },
    "can_wait": {
      "type": "boolean",
      "description": "needs_user: defer to next briefing (cheap, nobody blocked today, no deadline <12h); ignored if reversible=false or no briefing in window"
    },
    "deadline": {
      "type": "string",
      "description": "needs_user: duration (4h) or RFC 3339, 1m–30d; reversible only (default 24h)"
    },
    "also_done": {
      "type": "array",
      "maxItems": 6,
      "items": {"type": "string"},
      "description": "accepted: beyond brief; one line each"
    },
    "withdraw_needs_user": {
      "type": "boolean",
      "description": "accepted only, task in needs_user: withdraw and close silently (no card/push)"
    },
    "user_check": {
      "type": "boolean",
      "description": "accepted only: owner verifies result or active-work closure (\"Please verify\" until \"Pass\")"
    },
    "deferred_scope": {
      "type": "string",
      "maxLength": 600,
      "description": "accepted: Closeout text quote or deferred scope in owner's language"
    },
    "follow_up_todo_id": {
      "type": "string",
      "description": "Open follow-up for deferred_scope (part_of or after)"
    },
    "reversible": {
      "type": "boolean",
      "description": "deadline: recommend undoable? false for irreversible/visible_to_others; never auto-taken then"
    },
    "evidence": {
      "type": "object",
      "required": ["kind", "target", "wake", "next_actor"],
      "properties": {
        "kind": {
          "type": "string",
          "enum": ["person_reply", "merge_review", "external_event", "date", "watch"],
          "description": "External wait kind"
        },
        "target": {"type": "string", "maxLength": 200, "description": "Person or external object"},
        "wake": {"type": "string", "maxLength": 600, "description": "Observable change ending wait"},
        "next_actor": {"type": "string", "enum": ["external", "owner"], "description": "external: third party/system/time, no prior owner step; owner: use needs_user"},
        "url": {"type": "string", "maxLength": 2000, "description": "merge_review ready PR/MR; external_event unless deploy_contains"},
        "interaction_id": {"type": "string", "maxLength": 200, "description": "external_event: worker pending request ID (agents_list)"},
        "pr_event": {
          "type": "string",
          "enum": ["merged", "terminal", "terminal_or_review"],
          "description": "GitHub PR: merged, or external_event terminal/terminal_or_review"
        },
        "watch": {
          "type": "object",
          "required": ["machine", "command", "trigger"],
          "properties": {
            "machine": {"type": "string"},
            "command": {"type": "string", "maxLength": 4096},
            "interval_s": {"type": "integer", "minimum": 60, "default": 300},
            "timeout_s": {"type": "integer", "minimum": 1, "maximum": 120, "default": 30},
            "trigger": {"type": "string", "enum": ["exit_code", "changed", "match"]},
            "exit_code": {"type": "integer", "enum": [0, 1]},
            "match": {"type": "string", "maxLength": 2048}
          },
          "description": "watch only: changed starts with baseline; match is literal; hit requests review"
        },
        "deploy_contains": {
          "type": "object",
          "description": "external_event: replaces url; serving build contains commit",
          "required": ["environment", "repository", "commit"],
          "properties": {
            "environment": {"type": "string", "enum": ["local_hub"]},
            "repository": {"type": "string", "enum": ["nwverse/persona"]},
            "commit": {"type": "string", "pattern": "^[0-9a-fA-F]{40}$"}
          }
        },
        "contact": {
          "type": "object",
          "required": ["channel", "url", "sender", "sent_at", "request", "status"],
          "properties": {
            "channel": {"type": "string", "maxLength": 100},
            "url": {"type": "string", "maxLength": 2000, "description": "sent-message/receipt URL, not channel homepage"},
            "sender": {"type": "string", "maxLength": 200},
            "sent_at": {"type": "string", "format": "date-time", "description": "actual sent time, not future"},
            "request": {"type": "string", "maxLength": 600},
            "status": {"type": "string", "enum": ["sent"]}
          },
          "description": "Sent request; req for person_reply/merge_review"
        },
        "ready": {"type": "boolean", "enum": [true], "description": "merge_review only: PR/MR ready"},
        "reply": {
          "type": "object",
          "required": ["source", "brand", "app_id", "account_open_id", "person_open_id", "chat_id", "thread_id", "request_message_id"],
          "properties": {
            "source": {"type": "string", "enum": ["larkcli"]},
            "brand": {"type": "string", "enum": ["feishu", "lark"]},
            "app_id": {"type": "string"},
            "account_open_id": {"type": "string"},
            "person_open_id": {"type": "string", "description": "expected human OpenID in this app, not self"},
            "chat_id": {"type": "string"},
            "thread_id": {"type": "string", "description": "provider topic ID, not root-message ID"},
            "request_message_id": {"type": "string"}
          },
          "description": "person_reply: exact configured lark-cli reader IDs, not names; contact.url = topic AppLink. A verified reply asks supervisor review, not Agent delivery"
        }
      },
      "description": "parked required; inspect source. recorded_by output-only; missing legacy evidence unverified"
    }
  }
}
```

The supervisor can change title, criteria, modes or estimate. This log keeps the original brief and records changes and reasons for the owner's next digest, including criteria edits via agent_supervise or agent_send. Give the full done_when list; removed criteria appear at completion. For an owner-only step, ask via ask_user or task_review needs_user and retry in the owner's reply turn. Notify the Agent via agent_send. Scope resets overdue; a new estimate also resets estimate_due. A finished task past the settle window without an owner card needs task_review first; use needs_user or accepted with user_check when the owner must act.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["todo_id", "change", "why"],
  "properties": {
    "todo_id": {
      "type": "string",
      "description": "the task's todo id (todo_…)"
    },
    "inbox_item": {
      "type": "string",
      "description": "Inbox ID to link to the task and its Agents; omit to skip."
    },
    "title": {
      "type": "string",
      "description": "New task title; omit to keep."
    },
    "change": {
      "type": "string",
      "description": "{{if eq .Lang "en"}}what changes, in one sentence the owner can read (English), e.g. require verification in the test environment only, instead of a staged production rollout{{else if eq .Lang "ja"}}変更内容をユーザーが読める日本語の一文で記述します。例：段階的な本番検証を求めず、テスト環境でのみ検証する{{else}}what changes, in one sentence the owner can read (Chinese), e.g. 「不再要求灰度验证，改为只在测试环境验证」{{end}}"
    },
    "why": {
      "type": "string",
      "description": "{{if eq .Lang "en"}}why, in one sentence (English){{else if eq .Lang "ja"}}理由を日本語の一文で記述します{{else}}why, in one sentence (Chinese){{end}}"
    },
    "work_mode": {
      "type": "string",
      "enum": ["execute", "research", "coordinate"],
      "description": "New work mode; omit to keep."
    },
    "completion_mode": {
      "type": "string",
      "enum": ["inherit", "draft", "ready", "landed", "verified"],
      "description": "Omit to keep; inherit uses the delivery gate."
    },
    "done_when": {
      "type": "array",
      "minItems": 1,
      "maxItems": 6,
      "items": { "type": "string" },
      "description": "Full criteria list after the change; omit to keep."
    },
    "expect_minutes": {
      "type": "integer",
      "minimum": 0,
      "description": "Minutes from now; omit or 0 to keep."
    }
  }
}
```

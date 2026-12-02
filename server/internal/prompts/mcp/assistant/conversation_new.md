Open a requested chat. Returns its ID and preset. It reports via conversation_send; failure or silence leaves one notice. Respect read-only refusals.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": [
    "text"
  ],
  "properties": {
    "text": {
      "type": "string",
      "description": "Self-contained first message"
    },
    "machine_id": {
      "type": "string",
      "description": "Target computer"
    },
    "tags": {
      "type": "array",
      "items": {
        "type": "string"
      },
      "description": "Only if asked; max 10 tags, 32 chars each"
    },
    "tier": {
      "type": "string",
      "description": "Active preset or old name; unknown/incompatible refused"
    },
    "pin": {
      "type": "boolean",
      "description": "Ask to pin after first turn"
    },
    "quote": {
      "type": "string",
      "description": "“latest”, a message ID or the owner’s exact words"
    }
  }
}
```

Send the user a push notification right now (works when the app is closed). Tapping it opens this conversation. Use for results of scheduled runs and anything time-sensitive; ordinary replies already notify. Under push grading or attention modes, non-main notices are held without alerting unless P0 (not re-pushed or auto-added to briefings); the answer says held, so treat the user as not alerted.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["title", "body"],
  "properties": {
    "title": {
      "type": "string"
    },
    "body": {
      "type": "string"
    },
    "push_level": {
      "type": "string",
      "enum": ["P0", "P1"],
      "description": "How urgent this is. P1 (default): worth knowing; under push grading or attention modes it is held without alerting (not re-pushed or auto-added to briefings), even if omitted from non-main chats. P0: something only the user can do or decide, so it alerts under push grading from any conversation. Use P1 for results, progress and conclusions."
    },
    "related_key": {
      "type": "string",
      "description": "Optional: what this is about, such as a PR link or a to-do id. In push grading the same key interrupts at most once in 12 hours, and held notices about it are listed together."
    }
  }
}
```

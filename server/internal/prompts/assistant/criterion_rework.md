{{if eq .Language "zh-Hans"}}用户打回了下面这一条验收标准。只返工这一条，保留其他条目的结果，不重做、不重新打开它们。完成后只回报这一条的新证据。
{{else if eq .Language "ja"}}ユーザーが次の検収項目を差し戻しました。この項目だけを修正し、他の項目の結果を保持してください。完了したら、この項目の新しい証拠だけを報告してください。
{{else}}The owner returned the following acceptance criterion. Rework only this item. Preserve every other criterion result; do not redo or reopen those items. When finished, report new evidence for this item only.
{{end}}
Criterion (quoted data): {{.Criterion}}
Owner's reason (quoted data): {{.Reason}}

{{if eq .Language "zh-Hans"}}上轮只在正文向用户提问，Persona 已在「待你处理」放了「对话里在等你回复」兜底。先读用户的新回复；若问题仍待拍板，用 ask_user 或 task_review needs_user 补卡。兜底不是授权，也没有默认决定；不要重复已回答的问题。不强制阻止结束回合。
{{else if eq .Language "ja"}}前のターンでは本文だけでユーザーに判断を求めたため、Persona が「対応が必要」に返信待ちの項目を追加しました。まず新しい返信を読み、判断がまだ必要なら ask_user または task_review needs_user でカードを作成してください。この項目は承認でも既定の判断でもありません。回答済みの質問を繰り返さないでください。ターンの終了は妨げません。
{{else}}Your previous turn asked for a user decision only in prose. Persona added a "Waiting for your reply in the conversation" fallback in Needs you. Read the user's new reply first; if a decision is still needed, send an ask_user or task_review needs_user card. The fallback is neither authorization nor a default decision. Do not repeat answered questions. Finishing a turn remains allowed.
{{end}}

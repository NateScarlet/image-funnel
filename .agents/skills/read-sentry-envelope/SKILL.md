---
name: read-sentry-envelope
description: 读取自托管 Sentry 上报的 .envelope 文件（JSONL，单个 event 独占超长行）时提取紧凑摘要；避免把完整 traceback 与全部 breadcrumbs 塞进上下文。当用户给出 envelope 路径或要求分析 Sentry 事件时使用。
---

# 读取 Sentry Envelope

Sentry envelope 是 JSONL：头部、item 头、event 各占一行，其中 event 行可能长达数千字符（完整 traceback + 全部 breadcrumbs）。**不要用 `read` 工具直接读**——它会把长行截断到 2000 字符，既看不到完整错误，又容易误判异常类型。

## 使用方式

1. 默认只取摘要，把摘要纳入上下文即可：

   ```powershell
   pwsh -NoProfile -File .agents/skills/read-sentry-envelope/read-sentry-envelope.ps1 <envelope 路径>
   ```

   脚本输出：event_id / sent_at / release / environment / 异常 type / value 首尾片段（中间自动省略）/ mechanism / 触发 URL / 最后几条 breadcrumb。

2. **仅当摘要不足以判断**时才读取完整内容，例如需要完整 breadcrumbs 或 stacktrace 细节：

   ```powershell
   pwsh -NoProfile -File .agents/skills/read-sentry-envelope/read-sentry-envelope.ps1 <envelope 路径> -Full
   ```

   或直接用 `Get-Content -Raw -LiteralPath <路径>`。这是例外而非常规，不要默认使用。

## 约束

- 不要默认把完整 envelope 读进上下文：先摘要，摘要不够再按需回退。
- envelope 可能含本机用户名、绝对路径等敏感信息；对外发布（issue / PR / 文档）前必须脱敏。
- 本地事件存储目录见 `AGENTS.local.md`；脚本本身不硬编码任何本机路径。

## 参数

- `Path`（必填）：envelope 文件路径。
- `ValueChars`（默认 300）：异常 value 首尾各保留的字符数。
- `BreadcrumbCount`（默认 5）：显示最后几条 breadcrumb。
- `Full`：输出完整原文（仅在摘要不足时使用）。

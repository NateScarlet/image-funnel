# 读取 Sentry envelope（JSONL，event 独占一整行）并输出紧凑摘要。
# 目的：把「够用的诊断信息」送进上下文，而不是整段 traceback 与全部 breadcrumbs。
param(
    [Parameter(Mandatory = $true, Position = 0)]
    [string] $Path,

    # 异常 value 首尾各保留的字符数；中间省略部分用标记替代
    [int] $ValueChars = 300,

    # 显示最后几条 breadcrumb
    [int] $BreadcrumbCount = 5,

    # 逃生舱：摘要不足时输出完整原文（应作为例外而非常规）
    [switch] $Full
)

$ErrorActionPreference = 'Stop'

if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) {
    throw "Envelope 不存在：$Path"
}

if ($Full) {
    Get-Content -Raw -LiteralPath $Path
    return
}

# envelope 的每个 item 都是独立 JSON 行，不能用按行截断的读取方式
$content = Get-Content -Raw -LiteralPath $Path
$items = @(
    $content -split "\r?\n" |
        Where-Object { $_.Trim().Length -gt 0 } |
        ForEach-Object { $_ | ConvertFrom-Json }
)

if ($items.Count -lt 2) {
    throw "不是有效的 envelope（至少需要头部与 item 行）：$Path"
}

$header = $items[0]
$event = $items |
    Where-Object { $_.PSObject.Properties.Name -contains 'exception' } |
    Select-Object -First 1

if ($null -eq $event) {
    throw "未找到包含 exception 的 event item：$Path"
}

function Get-ClippedText {
    param([string] $Text, [int] $Head, [int] $Tail)

    if ([string]::IsNullOrEmpty($Text)) { return '' }
    if ($Text.Length -le ($Head + $Tail)) { return $Text }

    # 首尾都有价值：开头是调用链，结尾是真正的异常类型与消息
    $omitted = $Text.Length - $Head - $Tail
    return (
        $Text.Substring(0, $Head) +
        "`n... （中间省略 $omitted 字符） ...`n" +
        $Text.Substring($Text.Length - $Tail)
    )
}

# #region 摘要输出
$exceptions = @($event.exception.values)
$lines = @(
    '=== Sentry Envelope 摘要 ==='
    "文件: $([System.IO.Path]::GetFileName($Path))"
    "event_id: $($header.event_id)"
    "sent_at: $($header.sent_at)"
    "release: $($event.release)"
    "environment: $($event.environment)"
    "level: $($event.level)"
    "platform: $($event.platform)"
    ''
    "异常（共 $($exceptions.Count) 条）:"
)

foreach ($ex in $exceptions) {
    $lines += "  type: $($ex.type)"
    if ($ex.mechanism) {
        $lines += "  mechanism: $($ex.mechanism.type) (handled=$($ex.mechanism.handled))"
    }

    $value = [string] $ex.value
    $clipped = Get-ClippedText -Text $value -Head $ValueChars -Tail $ValueChars
    $lines += "  value (全长 $($value.Length) 字符，首尾各 $ValueChars):"
    foreach ($line in ($clipped -split "\r?\n")) {
        $lines += "    $line"
    }
    $lines += ''
}

if ($event.request -and $event.request.url) {
    $lines += "request.url: $($event.request.url)"
}

$crumbs = @($event.breadcrumbs)
if ($crumbs.Count -gt 0) {
    $shown = @($crumbs | Select-Object -Last $BreadcrumbCount)
    $lines += "breadcrumbs（最后 $($shown.Count) / $($crumbs.Count) 条）:"
    foreach ($crumb in $shown) {
        $detail = [string] $crumb.message
        if ([string]::IsNullOrEmpty($detail) -and $crumb.data) {
            $parts = @(
                foreach ($prop in $crumb.data.PSObject.Properties) {
                    "$($prop.Name)=$($prop.Value)"
                }
            )
            $detail = $parts -join ' '
        }
        $detail = Get-ClippedText -Text $detail -Head 160 -Tail 0
        $lines += "  [$($crumb.timestamp)] $($crumb.category): $detail"
    }
}

$lines += ''
$lines += '提示：摘要通常已足够；仅在需要完整 breadcrumb / stacktrace 时才读取整个 envelope。'
$lines -join "`n"
# #endregion

<#
.SYNOPSIS
迁移训练样本归档的 baseline：只保留能证明属于当前筛选的基线。

.DESCRIPTION
原地重写 <DataRoot>/training-samples-v2/samples.jsonl；原文件备份为 samples.jsonl.bak，CAS 图像块不变。
运行前必须先停止 ImageFunnel 应用，避免与服务的追加写入并发。
默认只预演；加 -Apply 才实际写入。

.PARAMETER DataRoot
ImageFunnel 数据目录。缺省时使用 IMAGE_FUNNEL_DATA_DIR；未设置时使用用户配置目录下的 io.github.natescarlet.image-funnel。

.PARAMETER Apply
实际写入。配合 -WhatIf 可再次预演。

.EXAMPLE
pwsh -NoProfile -File scripts/migrate-training-sample-baselines.ps1 -DataRoot C:\Data\ImageFunnel

.EXAMPLE
pwsh -NoProfile -File scripts/migrate-training-sample-baselines.ps1 -DataRoot C:\Data\ImageFunnel -Apply
#>
[CmdletBinding(SupportsShouldProcess)]
param(
    [string]${DataRoot} = '',
    [switch]${Apply}
)

${ErrorActionPreference} = 'Stop'

${ScriptDirectory} = Split-Path -Parent ${MyInvocation}.MyCommand.Path
${RepositoryRoot} = Split-Path -Parent ${ScriptDirectory}

${goArgs} = @()
if (-not [string]::IsNullOrWhiteSpace(${DataRoot})) {
    ${goArgs} += '-data-root'
    ${goArgs} += ${ExecutionContext}.SessionState.Path.GetUnresolvedProviderPathFromPSPath(${DataRoot})
}
if (${Apply} -and ${PSCmdlet}.ShouldProcess('training-samples-v2/samples.jsonl', '迁移 baseline')) {
    ${goArgs} += '-apply'
}

Push-Location ${RepositoryRoot}
try {
    & go run ./cmd/migrate-training-sample-baselines @goArgs
    if (${LASTEXITCODE} -ne 0) {
        throw "训练样本 baseline 迁移失败，退出码 ${LASTEXITCODE}"
    }
}
finally {
    Pop-Location
}

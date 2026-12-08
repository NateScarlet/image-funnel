<#
.SYNOPSIS
将已有训练样本归档中的用户路径标识迁移为加盐伪名化格式。

.DESCRIPTION
原地重写 <DataRoot>/training-samples-v2/samples.jsonl；原文件备份为 samples.jsonl.bak，CAS 图像块不变。
运行前必须先停止 ImageFunnel 应用。迁移遇到无法解析或格式不符合 v2 的记录会失败，原文件保持不变。
已脱敏归档重复运行不修改文件，也不产生新备份。

.PARAMETER DataRoot
ImageFunnel 数据目录。缺省时使用 IMAGE_FUNNEL_DATA_DIR；未设置时使用用户配置目录下的 io.github.natescarlet.image-funnel。

.PARAMETER WhatIf
不写入任何文件，只输出将被改动的记录数与字段数。

.EXAMPLE
pwsh -NoProfile -File scripts/migrate-training-sample-scrubbing.ps1 -DataRoot C:\Data\ImageFunnel -WhatIf
#>
[CmdletBinding(SupportsShouldProcess)]
param(
    [string]${DataRoot} = ''
)

${ErrorActionPreference} = 'Stop'

${ScriptDirectory} = Split-Path -Parent ${MyInvocation}.MyCommand.Path
${RepositoryRoot} = Split-Path -Parent ${ScriptDirectory}

${goArgs} = @()
if (-not [string]::IsNullOrWhiteSpace(${DataRoot})) {
    ${goArgs} += '-data-root'
    ${goArgs} += ${ExecutionContext}.SessionState.Path.GetUnresolvedProviderPathFromPSPath(${DataRoot})
}
if (${WhatIfPreference}) {
    ${goArgs} += '-whatif'
}

Push-Location ${RepositoryRoot}
try {
    & go run ./cmd/migrate-training-sample-scrubbing @goArgs
    if (${LASTEXITCODE} -ne 0) {
        throw "训练样本脱敏迁移失败，退出码 ${LASTEXITCODE}"
    }
}
finally {
    Pop-Location
}

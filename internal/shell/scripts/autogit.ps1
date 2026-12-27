# AutoGit RepoMemory — PowerShell integration hook (Windows PowerShell 5.1 & PowerShell 7+)
# Managed by `autogit memory install-shell`. Safe to dot-source multiple times.

if (-not $script:AutoGitMemoryLoaded) {
    $script:AutoGitMemoryLoaded = $true
    $script:AutoGitBinary = '__AUTOGIT_BINARY__'
    $script:AutoGitCaptureTimeoutMs = 3000
    $script:AutoGitSessionId = [guid]::NewGuid().ToString('N')
    $script:AutoGitInPrompt = $false

    $__ag_initialHist = Get-History -Count 1 -ErrorAction SilentlyContinue
    if ($null -ne $__ag_initialHist) {
        $script:AutoGitLastHistoryId = [int64]$__ag_initialHist.Id
    } else {
        $script:AutoGitLastHistoryId = -1
    }

    $__ag_existingPrompt = Get-Command prompt -CommandType Function -ErrorAction SilentlyContinue
    if ($null -ne $__ag_existingPrompt) {
        $script:AutoGitOriginalPrompt = $__ag_existingPrompt.ScriptBlock
    } else {
        $script:AutoGitOriginalPrompt = $null
    }
}

function script:Test-AutoGitInRepo {
    param([string]$StartPath)
    $dir = $StartPath
    while (-not [string]::IsNullOrWhiteSpace($dir)) {
        if (Test-Path -LiteralPath (Join-Path $dir '.git')) {
            return $true
        }
        $parent = Split-Path -Path $dir -Parent
        if ([string]::IsNullOrWhiteSpace($parent) -or $parent -eq $dir) {
            break
        }
        $dir = $parent
    }
    return $false
}

function script:Test-AutoGitInternalCommand {
    param([string]$CommandText)
    $trimmed = $CommandText.TrimStart()
    # Skip RepoMemory's own commands to avoid self-capture noise.
    if ($trimmed -match '(?is)^(?:&\s*)?(?:["'']?[^"''\r\n]*[\\/])?autogit(?:\.exe)?["'']?\s+memory\b') {
        return $true
    }
    return $false
}

function script:Invoke-AutoGitMemoryCapture {
    param(
        [string]$Cwd,
        [string]$CommandText,
        [int]$ExitCode,
        [int64]$DurationMs
    )
    $b64 = [Convert]::ToBase64String([System.Text.Encoding]::UTF8.GetBytes($CommandText))
    $shellName = if ($PSVersionTable.PSEdition -eq 'Core') { 'pwsh' } else { 'powershell' }

    $escapeArg = {
        param([string]$s)
        if ($s -match '[\s"]') {
            return '"' + ($s -replace '(\\*)"', '$1$1\"' -replace '(\\+)$', '$1$1') + '"'
        }
        return $s
    }

    $argsList = @(
        'memory',
        'capture',
        '--cwd', (& $escapeArg $Cwd),
        '--command-b64', $b64,
        '--exit-code', $ExitCode.ToString(),
        '--session-id', $script:AutoGitSessionId,
        '--shell', $shellName,
        '--duration-ms', $DurationMs.ToString(),
        '--source', 'powershell-hook'
    )

    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $script:AutoGitBinary
    $psi.Arguments = ($argsList -join ' ')
    $psi.UseShellExecute = $false
    $psi.CreateNoWindow = $true
    $psi.RedirectStandardOutput = $true
    $psi.RedirectStandardError = $true

    $proc = $null
    try {
        $proc = [System.Diagnostics.Process]::Start($psi)
        if ($null -ne $proc) {
            if (-not $proc.WaitForExit($script:AutoGitCaptureTimeoutMs)) {
                try { $proc.Kill() } catch {}
            }
        }
    } finally {
        if ($null -ne $proc) {
            try { $proc.Dispose() } catch {}
        }
    }
}

function global:prompt {
    # MUST run first before any cmdlet alters $? or $LASTEXITCODE.
    $__ag_ok = $?
    $__ag_ec = $global:LASTEXITCODE

    if ($__ag_ok) {
        $__ag_exit = 0
    } elseif ($null -ne $__ag_ec -and $__ag_ec -ne 0) {
        $__ag_exit = [int]$__ag_ec
    } else {
        $__ag_exit = 1
    }

    if (-not $script:AutoGitInPrompt -and $env:AUTOGIT_MEMORY_DISABLED -ne '1') {
        $script:AutoGitInPrompt = $true
        try {
            $__ag_hist = Get-History -Count 1 -ErrorAction SilentlyContinue
            if ($null -ne $__ag_hist -and [int64]$__ag_hist.Id -gt $script:AutoGitLastHistoryId) {
                $script:AutoGitLastHistoryId = [int64]$__ag_hist.Id
                $__ag_cmd = $__ag_hist.CommandLine
                if (-not [string]::IsNullOrWhiteSpace($__ag_cmd) -and -not (Test-AutoGitInternalCommand -CommandText $__ag_cmd)) {
                    $__ag_loc = Get-Location -ErrorAction SilentlyContinue
                    $__ag_cwd = if ($null -ne $__ag_loc) { $__ag_loc.ProviderPath } else { '' }
                    if (-not [string]::IsNullOrWhiteSpace($__ag_cwd) -and (Test-AutoGitInRepo -StartPath $__ag_cwd)) {
                        $__ag_dur = [int64]0
                        if ($null -ne $__ag_hist.StartExecutionTime -and $null -ne $__ag_hist.EndExecutionTime) {
                            $__ag_span = ($__ag_hist.EndExecutionTime - $__ag_hist.StartExecutionTime).TotalMilliseconds
                            if ($__ag_span -gt 0) {
                                $__ag_dur = [int64][Math]::Round($__ag_span)
                            }
                        }
                        Invoke-AutoGitMemoryCapture -Cwd $__ag_cwd -CommandText $__ag_cmd -ExitCode $__ag_exit -DurationMs $__ag_dur
                    }
                }
            }
        } catch {
            # Capture failures must never interrupt the user's shell.
        } finally {
            $script:AutoGitInPrompt = $false
        }
    }

    $global:LASTEXITCODE = $__ag_ec
    $__ag_promptText = if ($null -ne $script:AutoGitOriginalPrompt) {
        & $script:AutoGitOriginalPrompt
    } else {
        "PS $($executionContext.SessionState.Path.CurrentLocation)$('>' * ($nestedPromptLevel + 1)) "
    }
    $global:LASTEXITCODE = $__ag_ec
    return $__ag_promptText
}

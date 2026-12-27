<#
.SYNOPSIS
  Removes the 5Row TikTok LIVE agent for the current Windows user.

.DESCRIPTION
    powershell -NoProfile -ExecutionPolicy Bypass -File "$env:LOCALAPPDATA\5RowLiveAgent\uninstall.ps1"

  1. Removes the "5Row Live Agent" Task Scheduler task and the Startup-folder
     shortcut, if install.ps1 created them.
  2. Stops the agent if it runs from the install folder (only that exe path),
     and the bundled Piper python.exe (<InstallDir>\piper\python\python.exe).
  3. Deletes the install folder (%LOCALAPPDATA%\5RowLiveAgent or -InstallDir),
     including Piper if install.ps1 -WithPiper put it there. piperPath /
     piperModel in config.json then point to nothing and the agent reads
     names with the Windows voice again.
  4. ASKS before deleting the data folder %APPDATA%\5row_tiktok_live
     (config.json, the DPAPI-encrypted agent token and ElevenLabs key,
     tts-cache, audio clips). -RemoveData deletes it without asking,
     -KeepData keeps it without asking.

  Deleting the local token file does not revoke the token: revoke it in
  5Row Admin -> TikTok LIVE (see SECURITY.md) if the machine is no longer trusted.

.PARAMETER ConfigDir
  Data folder to offer for deletion if you ran the agent with -config-dir.
#>
[CmdletBinding()]
param(
  [string]$InstallDir = (Join-Path $env:LOCALAPPDATA '5RowLiveAgent'),
  [string]$ConfigDir = (Join-Path $env:APPDATA '5row_tiktok_live'),
  [switch]$RemoveData,
  [switch]$KeepData
)

Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'

$ExeName  = '5row-live-agent.exe'
$TaskName = '5Row Live Agent'
function Say([string]$msg) { Write-Host "[5row] $msg" }

# The script may live inside the folder it deletes: work from elsewhere.
Set-Location -LiteralPath $env:TEMP

# --- 1. autostart ----------------------------------------------------------------
$task = Get-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
if ($task) {
  Stop-ScheduledTask -TaskName $TaskName -ErrorAction SilentlyContinue
  Unregister-ScheduledTask -TaskName $TaskName -Confirm:$false
  Say "removed Task Scheduler task '$TaskName'"
}
$lnk = Join-Path ([Environment]::GetFolderPath('Startup')) '5Row Live Agent.lnk'
if (Test-Path -LiteralPath $lnk) {
  Remove-Item -LiteralPath $lnk -Force
  Say "removed Startup shortcut $lnk"
}

# --- 2. stop the installed agent -----------------------------------------------------
$dstExe = Join-Path $InstallDir $ExeName
Get-Process -Name ([IO.Path]::GetFileNameWithoutExtension($ExeName)) -ErrorAction SilentlyContinue |
  Where-Object { $_.Path -and ($_.Path -ieq $dstExe) } |
  ForEach-Object {
    Say "stopping agent (pid $($_.Id))"
    Stop-Process -Id $_.Id
    $_.WaitForExit(5000) | Out-Null
  }
$piperPy = Join-Path $InstallDir 'piper\python\python.exe'
Get-Process -Name 'python' -ErrorAction SilentlyContinue |
  Where-Object { $_.Path -and ($_.Path -ieq $piperPy) } |
  ForEach-Object {
    Say "stopping Piper (pid $($_.Id))"
    Stop-Process -Id $_.Id
    $_.WaitForExit(5000) | Out-Null
  }

# --- 3. program files -------------------------------------------------------------------
if (Test-Path -LiteralPath $InstallDir) {
  if (-not (Test-Path -LiteralPath $dstExe)) {
    Say "$InstallDir has no $ExeName; not deleting it (wrong -InstallDir?)"
  } else {
    # Remove-Item -Recurse can fail once on a big tree (Piper): retry.
    for ($i = 0; $i -lt 3 -and (Test-Path -LiteralPath $InstallDir); $i++) {
      try { Remove-Item -LiteralPath $InstallDir -Recurse -Force } catch { Start-Sleep -Seconds 2 }
    }
    if (Test-Path -LiteralPath $InstallDir) { throw "could not delete $InstallDir (a file in it is in use?)" }
    Say "removed $InstallDir"
  }
} else {
  Say "$InstallDir not found (already removed)"
}

# --- 4. data (ask) ---------------------------------------------------------------------------
if (Test-Path -LiteralPath $ConfigDir) {
  $delete = $false
  if ($RemoveData) { $delete = $true }
  elseif (-not $KeepData) {
    Write-Host ""
    Write-Host "Data folder: $ConfigDir"
    Write-Host "  config.json (+ config.json.before-piper), agent_token.dpapi, elevenlabs_api_key.dpapi, tts-cache, audio"
    $ans = Read-Host "Delete it too? [y/N]"
    $delete = ($ans -match '^(y|yes|c|co)$')
  }
  if ($delete) {
    Remove-Item -LiteralPath $ConfigDir -Recurse -Force
    Say "removed $ConfigDir"
  } else {
    Say "kept $ConfigDir"
  }
}

Say "done. Remember to revoke the agent token in 5Row Admin -> TikTok LIVE if this machine is no longer trusted."

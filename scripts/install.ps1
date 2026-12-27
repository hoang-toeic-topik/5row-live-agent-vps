<#
.SYNOPSIS
  Installs the 5Row TikTok LIVE agent for the current Windows user.

.DESCRIPTION
  Run this from the folder where you extracted the release zip:

    powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 [-Autostart]

  What it does, and nothing else:
    1. Checks the SHA-256 of 5row-live-agent.exe against checksums.sha256 that
       ships next to it. It stops if the hash is missing or does not match.
    2. Stops a running copy of the agent started from the install folder
       (only that exe path; nothing else is touched).
    3. Copies the exe, uninstall.ps1, the docs and config.example.json to
       %LOCALAPPDATA%\5RowLiveAgent (or -InstallDir), and checks the hash again.
    4. With -Autostart: registers a Task Scheduler task "5Row Live Agent" that
       starts the agent at YOUR logon, in your interactive desktop session,
       with -no-browser. If Windows refuses the task without admin rights, it
       creates a shortcut in your Startup folder instead.

  It does not need administrator rights, does not change Defender, Firewall
  or execution-policy settings, does not download anything and does not run
  anything except the agent itself (only when -Start is given).
  Settings and the encrypted agent token stay in %APPDATA%\5row_tiktok_live
  (created by the agent itself) and are never touched by this script.

.PARAMETER InstallDir
  Target folder. Default: %LOCALAPPDATA%\5RowLiveAgent

.PARAMETER Autostart
  Start the agent automatically when this user logs on.

.PARAMETER DelaySeconds
  Delay after logon before the agent starts (default 30 s, gives TikFinity
  time to start).

.PARAMETER ConfigDir
  Optional: passed to the agent as -config-dir in the autostart task.

.PARAMETER EnvFile
  Optional: passed to the agent as -env-file (dotenv with ELEVENLABS_*).

.PARAMETER Start
  Start the agent (with -no-browser) right after installing.
#>
[CmdletBinding()]
param(
  [string]$InstallDir = (Join-Path $env:LOCALAPPDATA '5RowLiveAgent'),
  [switch]$Autostart,
  [ValidateRange(0, 3600)][int]$DelaySeconds = 30,
  [string]$ConfigDir = '',
  [string]$EnvFile = '',
  [switch]$Start
)

Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'

$ExeName  = '5row-live-agent.exe'
$TaskName = '5Row Live Agent'
$Src      = $PSScriptRoot
$Files    = @($ExeName, 'uninstall.ps1', 'README.md', 'SECURITY.md', 'config.example.json', 'checksums.sha256', 'THIRD-PARTY-three.js-LICENSE.txt')

function Say([string]$msg) { Write-Host "[5row] $msg" }

function Get-ExpectedHash([string]$sumFile, [string]$name) {
  if (-not (Test-Path -LiteralPath $sumFile)) { throw "checksums.sha256 not found next to install.ps1 ($sumFile)" }
  foreach ($line in Get-Content -LiteralPath $sumFile) {
    # sha256sum format: "<64 hex>  <name>" (a '*' before the name = binary mode)
    if ($line -match '^\s*([0-9a-fA-F]{64})\s+\*?(.+?)\s*$' -and $Matches[2] -eq $name) {
      return $Matches[1].ToLowerInvariant()
    }
  }
  throw "no SHA-256 for $name in $sumFile"
}

function Assert-Hash([string]$path, [string]$expected) {
  $actual = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash.ToLowerInvariant()
  if ($actual -ne $expected) {
    throw "SHA-256 mismatch for ${path}`n  expected $expected`n  actual   $actual`nDo not run this file. Download the release again."
  }
}

function Quote-Arg([string]$a) { if ($a -match '[\s"]') { '"' + ($a -replace '"', '\"') + '"' } else { $a } }

# --- 1. verify the package --------------------------------------------------
$srcExe = Join-Path $Src $ExeName
if (-not (Test-Path -LiteralPath $srcExe)) { throw "$ExeName not found in $Src. Run install.ps1 from the extracted release folder." }
$expected = Get-ExpectedHash (Join-Path $Src 'checksums.sha256') $ExeName
Assert-Hash $srcExe $expected
Say "verified $ExeName  sha256 $expected"

# --- 2. stop a running copy from the install folder ---------------------------
$dstExe = Join-Path $InstallDir $ExeName
$running = @(Get-Process -Name ([IO.Path]::GetFileNameWithoutExtension($ExeName)) -ErrorAction SilentlyContinue |
  Where-Object { $_.Path -and ($_.Path -ieq $dstExe) })
foreach ($p in $running) {
  Say "stopping running agent (pid $($p.Id)) to replace it"
  Stop-Process -Id $p.Id
  $p.WaitForExit(5000) | Out-Null
}

# --- 3. copy -----------------------------------------------------------------
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
foreach ($f in $Files) {
  $s = Join-Path $Src $f
  if (Test-Path -LiteralPath $s) {
    Copy-Item -LiteralPath $s -Destination (Join-Path $InstallDir $f) -Force
    # Files were checked by hash; drop the downloaded-from-internet mark.
    Unblock-File -LiteralPath (Join-Path $InstallDir $f) -ErrorAction SilentlyContinue
  }
}
Assert-Hash $dstExe $expected
Say "installed to $InstallDir"

# --- 4. autostart ---------------------------------------------------------------
$agentArgs = @('-no-browser')
if ($ConfigDir) { $agentArgs += @('-config-dir', $ConfigDir) }
if ($EnvFile)   { $agentArgs += @('-env-file', $EnvFile) }
$argLine = ($agentArgs | ForEach-Object { Quote-Arg $_ }) -join ' '

if ($Autostart) {
  $user = [Security.Principal.WindowsIdentity]::GetCurrent().Name
  try {
    $action    = New-ScheduledTaskAction -Execute $dstExe -Argument $argLine -WorkingDirectory $InstallDir
    $trigger   = New-ScheduledTaskTrigger -AtLogOn -User $user
    if ($DelaySeconds -gt 0) { $trigger.Delay = 'PT{0}S' -f $DelaySeconds }
    $principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Limited
    $settings  = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries `
                   -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew `
                   -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
    Register-ScheduledTask -TaskName $TaskName -Action $action -Trigger $trigger -Principal $principal `
      -Settings $settings -Description '5Row TikTok LIVE agent (operator UI http://127.0.0.1:19190/)' -Force | Out-Null
    Say "autostart: Task Scheduler task '$TaskName' runs at logon of $user (interactive, not elevated)"
  } catch {
    Say "Task Scheduler refused the task ($($_.Exception.Message.Trim())); using a Startup-folder shortcut instead"
    $lnk = Join-Path ([Environment]::GetFolderPath('Startup')) '5Row Live Agent.lnk'
    $sh = New-Object -ComObject WScript.Shell
    $sc = $sh.CreateShortcut($lnk)
    $sc.TargetPath = $dstExe
    $sc.Arguments = $argLine
    $sc.WorkingDirectory = $InstallDir
    $sc.Description = '5Row TikTok LIVE agent'
    $sc.Save()
    Say "autostart: shortcut $lnk"
  }
}

if ($Start) {
  Start-Process -FilePath $dstExe -ArgumentList $argLine -WorkingDirectory $InstallDir
  Say "started; operator UI http://127.0.0.1:19190/  overlay http://127.0.0.1:19190/overlay"
}

Say "done. Next: open http://127.0.0.1:19190/ and paste the agent token (Connection panel)."
Say "uninstall: powershell -NoProfile -ExecutionPolicy Bypass -File `"$InstallDir\uninstall.ps1`""

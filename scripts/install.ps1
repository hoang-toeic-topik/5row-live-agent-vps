<#
.SYNOPSIS
  Installs the 5Row TikTok LIVE agent for the current Windows user.

.DESCRIPTION
  Run this from the folder where you extracted the release zip:

    powershell -NoProfile -ExecutionPolicy Bypass -File .\install.ps1 [-Autostart] [-WithPiper]

  What it does, and nothing else:
    1. Checks the SHA-256 of 5row-live-agent.exe against checksums.sha256 that
       ships next to it. It stops if the hash is missing or does not match.
    2. Stops a running copy of the agent started from the install folder
       (only that exe path; nothing else is touched).
    3. Copies the exe, uninstall.ps1, the docs and config.example.json to
       %LOCALAPPDATA%\5RowLiveAgent (or -InstallDir), and checks the hash again.
    3b. With -WithPiper (only in the "-piper.zip" release): installs Piper, the
       offline voice that reads viewer names, to <InstallDir>\piper. Every file
       is listed in piper\files.sha256, whose own hash is in checksums.sha256;
       only listed files are copied and each copy is hash-checked. Nothing is
       downloaded, unzipped or pip-installed: the folder is ready-made.
       Then it runs Piper once on a test sentence (offline, about 2 s) and, if
       that works, sets piperPath / piperArgs / piperModel in the agent's
       config.json (old file kept as config.json.before-piper). Piper needs the
       Microsoft Visual C++ 2015-2022 Redistributable (x64) 14.40 or newer;
       the script says so if it is missing or older.
  4. With -Autostart: registers a Task Scheduler task "5Row Live Agent" that
       starts the agent at YOUR logon, in your interactive desktop session,
       with -no-browser. If Windows refuses the task without admin rights, it
       creates a shortcut in your Startup folder instead.

  It does not need administrator rights, does not change Defender, Firewall
  or execution-policy settings, does not download anything and does not run
  anything except the agent itself (only when -Start is given) and, with
  -WithPiper, the bundled python.exe (test sentence + config update).
  Settings and the encrypted agent token stay in %APPDATA%\5row_tiktok_live
  (created by the agent itself). Only -WithPiper changes config.json, and
  only the three piper* keys.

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

.PARAMETER WithPiper
  Install the bundled Piper TTS (needs the "-piper.zip" release).

.PARAMETER SkipPiperTest
  With -WithPiper: do not run the test sentence; write the config anyway.

.PARAMETER NoPiperConfig
  With -WithPiper: do not change config.json (set piperPath, piperArgs and
  piperModel yourself; the script prints the values).
#>
[CmdletBinding()]
param(
  [string]$InstallDir = (Join-Path $env:LOCALAPPDATA '5RowLiveAgent'),
  [switch]$Autostart,
  [ValidateRange(0, 3600)][int]$DelaySeconds = 30,
  [string]$ConfigDir = '',
  [string]$EnvFile = '',
  [switch]$Start,
  [switch]$WithPiper,
  [switch]$SkipPiperTest,
  [switch]$NoPiperConfig
)

Set-StrictMode -Version 2.0
$ErrorActionPreference = 'Stop'

$ExeName  = '5row-live-agent.exe'
$TaskName = '5Row Live Agent'
$Src      = $PSScriptRoot
$Files    = @($ExeName, 'uninstall.ps1', 'README.md', 'SECURITY.md', 'config.example.json', 'checksums.sha256', 'THIRD-PARTY-three.js-LICENSE.txt', 'THIRD-PARTY-piper-NOTICE.txt')
$PiperVoice = 'vi_VN-vais1000-medium.onnx'
$PiperArgs  = @('-I', '-X', 'utf8', '-m', 'piper_tts')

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

function Read-Manifest([string]$sumFile) {
  # piper\files.sha256: "<64 hex>  <relative/path>", forward slashes. Paths are
  # checked so that a file can only land inside the piper folder.
  $list = New-Object System.Collections.Generic.List[object]
  foreach ($line in Get-Content -LiteralPath $sumFile) {
    if (-not $line.Trim()) { continue }
    if ($line -notmatch '^([0-9a-f]{64})  ([A-Za-z0-9_.+!@=~,\- /]+)$') { throw "bad line in ${sumFile}: $line" }
    $rel = $Matches[2]
    if ($rel.StartsWith('/') -or ($rel -split '/' | Where-Object { $_ -eq '..' -or $_ -eq '.' -or $_ -eq '' })) {
      throw "unsafe path in ${sumFile}: $rel"
    }
    $list.Add([pscustomobject]@{ Hash = $Matches[1]; Rel = $rel })
  }
  if ($list.Count -lt 100) { throw "$sumFile lists only $($list.Count) files" }
  return $list
}

function Stop-FromPath([string]$name, [string]$path) {
  Get-Process -Name $name -ErrorAction SilentlyContinue |
    Where-Object { $_.Path -and ($_.Path -ieq $path) } |
    ForEach-Object { Say "stopping $name (pid $($_.Id))"; Stop-Process -Id $_.Id; $_.WaitForExit(5000) | Out-Null }
}

function Remove-Tree([string]$path) {
  # Remove-Item -Recurse sometimes fails once on big trees (files still being released).
  for ($i = 0; $i -lt 3 -and (Test-Path -LiteralPath $path); $i++) {
    try { Remove-Item -LiteralPath $path -Recurse -Force } catch { Start-Sleep -Seconds 2 }
  }
  if (Test-Path -LiteralPath $path) { throw "could not delete $path (a file in it is in use?)" }
}

function Test-Piper([string]$py, [string]$model, [string]$workDir) {
  # One offline synthesis of a test sentence; $true if a WAV came out.
  $wav = Join-Path $env:TEMP ('5row-piper-test-{0}.wav' -f $PID)
  Remove-Item -LiteralPath $wav -Force -ErrorAction SilentlyContinue
  $psi = New-Object System.Diagnostics.ProcessStartInfo
  $psi.FileName = $py
  $psi.Arguments = (($PiperArgs + @('-m', $model, '-f', $wav)) | ForEach-Object { Quote-Arg $_ }) -join ' '
  $psi.WorkingDirectory = $workDir
  $psi.UseShellExecute = $false
  $psi.CreateNoWindow = $true
  $psi.RedirectStandardInput = $true
  $psi.RedirectStandardOutput = $true
  $psi.RedirectStandardError = $true
  $p = [System.Diagnostics.Process]::Start($psi)
  $outTask = $p.StandardOutput.ReadToEndAsync()
  $errTask = $p.StandardError.ReadToEndAsync()
  # UTF-8 bytes on stdin, as the agent sends them.
  $bytes = (New-Object System.Text.UTF8Encoding $false).GetBytes(("Xin ch{0}o, Nguy{1}n {2}{3}c.`n" -f [char]0x00E0, [char]0x1EC5, [char]0x0110, [char]0x1EE9))
  $p.StandardInput.BaseStream.Write($bytes, 0, $bytes.Length)
  $p.StandardInput.Close()
  if (-not $p.WaitForExit(120000)) { $p.Kill(); Say 'Piper test: no answer after 120 s'; return $false }
  $p.WaitForExit()
  $err = $errTask.Result + $outTask.Result
  $ok = ($p.ExitCode -eq 0) -and (Test-Path -LiteralPath $wav) -and ((Get-Item -LiteralPath $wav).Length -gt 1000)
  if (-not $ok) {
    $tail = ($err -split "`r?`n" | Where-Object { $_ } | Select-Object -Last 6) -join "`n    "
    Say "Piper test failed (exit $($p.ExitCode)):`n    $tail"
    if ($p.ExitCode -eq -1073741819) {
      Say '  0xC0000005 = access violation: almost always an old Visual C++ runtime (older than 14.40).'
      Say '  Install https://aka.ms/vs/17/release/vc_redist.x64.exe (admin) and run install.ps1 -WithPiper again.'
    }
  }
  Remove-Item -LiteralPath $wav -Force -ErrorAction SilentlyContinue
  return $ok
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

# --- 3b. Piper (offline voice for viewer names) ------------------------------------
if ($WithPiper) {
  $pSrc = Join-Path $Src 'piper'
  $pSum = Join-Path $pSrc 'files.sha256'
  if (-not (Test-Path -LiteralPath $pSum)) {
    throw "piper\files.sha256 not found in $Src. -WithPiper needs the 5row-live-agent-<version>-windows-amd64-piper.zip release."
  }
  Assert-Hash $pSum (Get-ExpectedHash (Join-Path $Src 'checksums.sha256') 'piper/files.sha256')
  $manifest = Read-Manifest $pSum
  $pDst = Join-Path $InstallDir 'piper'
  $py = Join-Path $pDst 'python\python.exe'
  $model = Join-Path $pDst $PiperVoice
  Stop-FromPath 'python' $py
  if (Test-Path -LiteralPath $pDst) { Remove-Tree $pDst }   # clean copy, no stale files
  Say "installing Piper to $pDst ($($manifest.Count) files, checking each SHA-256)"
  $n = 0
  foreach ($e in $manifest) {
    if ($e.Rel.StartsWith('source/')) { continue }   # GPL source stays in the zip
    $relWin = $e.Rel.Replace('/', '\')
    $s = Join-Path $pSrc $relWin
    $d = Join-Path $pDst $relWin
    if (-not (Test-Path -LiteralPath $s)) { throw "missing piper\$relWin in the extracted zip" }
    $dir = Split-Path -Parent $d
    if (-not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Force -Path $dir | Out-Null }
    Copy-Item -LiteralPath $s -Destination $d -Force
    Assert-Hash $d $e.Hash
    Unblock-File -LiteralPath $d -ErrorAction SilentlyContinue
    $n++
  }
  Copy-Item -LiteralPath $pSum -Destination (Join-Path $pDst 'files.sha256') -Force
  Say "Piper: $n files installed and verified"

  $sys = [Environment]::GetFolderPath('System')
  $vc = @('msvcp140.dll', 'msvcp140_1.dll', 'vcruntime140.dll', 'vcruntime140_1.dll') |
    Where-Object { -not (Test-Path -LiteralPath (Join-Path $sys $_)) }
  # onnxruntime is built with VS 2022 17.10+, which needs msvcp140.dll 14.40 or newer:
  # with an older runtime (e.g. 14.29) python.exe dies with 0xC0000005 (exit -1073741819).
  $vcVer = $null
  $vcKey = Get-ItemProperty -LiteralPath 'HKLM:\SOFTWARE\Microsoft\VisualStudio\14.0\VC\Runtimes\x64' -ErrorAction SilentlyContinue
  if ($vcKey -and $null -ne $vcKey.Major -and $null -ne $vcKey.Minor) {
    $vcVer = [version]('{0}.{1}.{2}' -f $vcKey.Major, $vcKey.Minor, [int]$vcKey.Bld)
  }
  $vcOld = (-not $vcVer) -or ($vcVer -lt [version]'14.40')
  if ($vc -or $vcOld) {
    if ($vc) { Say "WARNING: $($vc -join ', ') not found in $sys." }
    if ($vcVer) { Say "WARNING: Visual C++ runtime x64 is $vcVer; Piper (onnxruntime) needs 14.40 or newer." }
    else { Say 'WARNING: Visual C++ runtime x64 version not found in the registry; Piper (onnxruntime) needs 14.40 or newer.' }
    Say '  Install the Microsoft Visual C++ 2015-2022 Redistributable x64 14.40+ (admin):'
    Say '  https://aka.ms/vs/17/release/vc_redist.x64.exe'
    Say '  (see https://learn.microsoft.com/cpp/windows/latest-supported-vc-redist), then run install.ps1 -WithPiper again.'
  }

  $piperOk = $true
  if (-not $SkipPiperTest) {
    $t0 = Get-Date
    try { $piperOk = Test-Piper $py $model $pDst }
    catch { Say "Piper test could not start: $($_.Exception.Message)"; $piperOk = $false }
    if ($piperOk) { Say ('Piper test sentence OK ({0:N1} s)' -f ((Get-Date) - $t0).TotalSeconds) }
  }
  $cfgDir = if ($ConfigDir) { $ConfigDir } else { Join-Path $env:APPDATA '5row_tiktok_live' }
  $cfgFile = Join-Path $cfgDir 'config.json'
  if ($NoPiperConfig -or -not $piperOk) {
    if (-not $piperOk) { Say 'config.json NOT changed because the Piper test failed (names use the Windows voice).' }
    Say "Set these in $cfgFile (or the operator UI) when Piper works:"
    Say "  piperPath  = $py"
    Say "  piperArgs  = [$(($PiperArgs | ForEach-Object { '"' + $_ + '"' }) -join ',')]"
    Say "  piperModel = $model"
  } else {
    & $py -I -S (Join-Path $pDst 'set_config.py') $cfgFile $py $model
    if ($LASTEXITCODE -ne 0) { Say "could not update $cfgFile (exit $LASTEXITCODE); set piperPath / piperArgs / piperModel by hand" }
    else { Say "Piper enabled in $cfgFile (restart the agent if it runs from another folder)" }
  }
}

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

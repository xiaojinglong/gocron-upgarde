# Explicitly exercises a database outage in the isolated local GoCron Compose stack.
$ErrorActionPreference = 'Stop'
if (-not $env:GOCRON_SMOKE_AUTH_TOKEN) { throw 'An administrator browser session token is required in GOCRON_SMOKE_AUTH_TOKEN before testing the database outage.' }
Push-Location (Join-Path $PSScriptRoot '..')
try {
  function Invoke-Compose([string[]]$Arguments) {
    & docker compose --env-file '.local/compose.env' @Arguments
    if ($LASTEXITCODE -ne 0) { throw "Docker Compose failed: $($Arguments -join ' ')" }
  }
  function Get-SchedulerIdentity {
    $container = Invoke-Compose @('ps','-q','scheduler')
    $state = & docker inspect --format '{{.Id}} {{.State.Pid}} {{.RestartCount}}' $container
    if ($LASTEXITCODE -ne 0 -or !$state) { throw 'Cannot determine scheduler identity.' }
    $state
  }
  $before = Get-SchedulerIdentity
  $outageStarted = $false
  try {
    $outageStarted = $true
    Invoke-Compose @('stop','db') | Out-Null
    # Exceed the lease probe interval and its timeout before restoring MySQL.
    Start-Sleep -Seconds 8
    if ((Get-SchedulerIdentity) -ne $before) { throw 'Scheduler restarted during MySQL outage.' }
    $status = Invoke-WebRequest -UseBasicParsing 'http://127.0.0.1:15920/api/install/status' -TimeoutSec 3
    if ($status.StatusCode -ne 200) { throw 'Web server did not stay reachable during outage.' }
  } finally {
    if ($outageStarted) { Invoke-Compose @('start','db') | Out-Null }
  }
  $deadline = [DateTime]::UtcNow.AddSeconds(90)
  do {
    $previousPreference = $ErrorActionPreference
    try {
      $ErrorActionPreference = 'Continue'
      $output = & powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/local-check.ps1 -RunTask 2>&1
      $testExit = $LASTEXITCODE
    } finally { $ErrorActionPreference = $previousPreference }
    if ($testExit -eq 0) { break }
    Start-Sleep -Seconds 2
  } while ([DateTime]::UtcNow -lt $deadline)
  if ($testExit -ne 0) { throw "GoCron did not resume task processing: $($output -join ' ')" }
  if ((Get-SchedulerIdentity) -ne $before) { throw 'Scheduler identity changed during recovery.' }
  $output
  Write-Host 'Verified: MySQL interruption and HTTP/Shell execution recovery without scheduler restart.'
} finally { Pop-Location }

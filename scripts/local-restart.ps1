# Restart an existing local deployment. Never initialize a new database or remove volumes.
param([switch]$All)
$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
  if (-not (Test-Path -LiteralPath '.local/compose.env' -PathType Leaf)) {
    throw 'Original .local/compose.env not found. Restore configuration before restarting.'
  }
  $compose = @('compose','--env-file','.local/compose.env')
  $services = & docker @compose ps --all --services
  if ($LASTEXITCODE -ne 0) { throw 'Docker is unavailable.' }
  foreach ($name in 'db','scheduler','node') {
    if ($services -notcontains $name) { throw "Existing $name container not found. Check project and original volumes; no changes made." }
  }
  if ($All) {
    & docker @compose stop -t 25 scheduler node db
    if ($LASTEXITCODE -ne 0) { throw 'Stop failed. Inspect docker compose ps -a.' }
  } else {
    & docker @compose stop -t 25 scheduler
    if ($LASTEXITCODE -ne 0) { throw 'Scheduler stop failed.' }
  }
  & docker @compose start db node
  if ($LASTEXITCODE -ne 0) { throw 'Could not start existing database/node containers.' }
  & docker @compose start scheduler
  if ($LASTEXITCODE -ne 0) { throw 'Could not start existing scheduler.' }
  $deadline = [DateTime]::UtcNow.AddSeconds(120)
  do {
    $status = $null
    try { $status = Invoke-RestMethod 'http://127.0.0.1:15920/api/install/status' -TimeoutSec 3 } catch { }
    if ($null -ne $status -and $status.code -eq 0) {
      if ($status.data -ne $true) { throw 'Existing installation was not recognized. Restore original configuration; do not reinstall.' }
      & docker @compose ps
      Write-Host 'Existing installation ready: http://127.0.0.1:15920/'
      return
    }
    Start-Sleep -Seconds 2
  } while ([DateTime]::UtcNow -lt $deadline)
  throw 'Installation status not ready. Check database and scheduler logs; no data has been deleted.'
} finally { Pop-Location }

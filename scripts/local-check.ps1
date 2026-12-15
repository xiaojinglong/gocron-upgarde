# Initialize the isolated Compose installation and check the bundled UI and TLS node.
param([switch]$RunTask, [switch]$CheckNewFeatures, [switch]$CheckDashboardTrend, [switch]$PublicOnly)
$ErrorActionPreference = 'Stop'
Push-Location (Join-Path $PSScriptRoot '..')
try {
  $base = 'http://127.0.0.1:15920'
  $secretFile = '.local/admin-password.txt'
  if (-not (Test-Path $secretFile)) {
    $bytes = New-Object byte[] 24
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    Set-Content -LiteralPath $secretFile -Value ([Convert]::ToBase64String($bytes)) -Encoding ascii
  }
  $secret = (Get-Content -LiteralPath $secretFile -Raw).Trim()
  $db = ((Get-Content -LiteralPath '.local/compose.env' -Raw).Trim() -split '=',2)[1]
  function Get-Api($Path, $Verb = 'Get', $Payload = $null, $Auth = @{}) {
    $req = @{Uri="$base/api$Path"; Method=$Verb; Headers=$Auth; TimeoutSec=15 }
    if ($null -ne $Payload) { $req.Body = $Payload; $req.ContentType = 'application/x-www-form-urlencoded' }
    $r = Invoke-RestMethod @req
    if ($r.code -ne 0) { throw "$Verb $Path returned $($r.code): $($r.message)" }
    $r.data
  }
  if (-not (Get-Api '/install/status')) {
    Get-Api '/install/store' Post @{db_type='mysql';db_host='db';db_port='3306';db_username='gocron';db_password=$db;db_name='gocron';admin_username='admin';admin_password=$secret;confirm_admin_password=$secret;admin_email='admin@localhost.test'} | Out-Null
  }
  if (-not (Get-Api '/install/status')) { throw 'Installation state was not committed.' }
  $page = Invoke-WebRequest -UseBasicParsing "$base/" -TimeoutSec 10
  $asset = [regex]::Match($page.Content,'src=["'']?(/?public/static/[^"'' >]+\.js)').Groups[1].Value.TrimStart('/')
  if (-not $asset) { throw 'Home page did not reference a bundled script.' }
  if ((Invoke-WebRequest -UseBasicParsing "$base/$asset" -TimeoutSec 10).StatusCode -ne 200) { throw 'Bundled script is not served.' }
  if ($PublicOnly) {
    $challenge = Get-Api '/user/captcha'
    if (-not $challenge.id -or $challenge.image -notmatch '^data:image/png;base64,') { throw 'Login CAPTCHA endpoint did not return a PNG challenge.' }
    Write-Host 'Verified: installation, UI assets, CAPTCHA challenge.'
    return
  }
  if (-not $env:GOCRON_SMOKE_AUTH_TOKEN) { throw 'Sign in through the browser first and supply its admin session token in GOCRON_SMOKE_AUTH_TOKEN, or use -PublicOnly.' }
  $auth = @{'Auth-Token'=$env:GOCRON_SMOKE_AUTH_TOKEN}
  $list = Get-Api '/host/all' Get $null $auth
  $node = $list | Where-Object { $_.name -eq 'node' } | Select-Object -First 1
  if (-not $node) {
    Get-Api '/host/store' Post @{name='node';alias='Local Compose node';port='5921'} $auth | Out-Null
    $node = Get-Api '/host/all' Get $null $auth | Where-Object { $_.name -eq 'node' } | Select-Object -First 1
  }
  if (-not $node.id) { throw 'Compose node was not registered.' }
  Get-Api "/host/ping/$($node.id)" Get $null $auth | Out-Null
  function Test-Task([string]$Protocol, [string]$Command, [string]$Expected, [bool]$DisableLog = $false) {
    $name = 'compose-smoke-' + [Guid]::NewGuid().ToString('N').Substring(0, 12)
    $taskForm = @{name=$name;level='2';dependency_status='1';protocol=$Protocol;command=$Command;http_method='1';timeout='10';multi='2';notify_status='1';notify_type='2';host_id=$node.id}
    if ($DisableLog) { $taskForm.disable_execution_log = 'true' }
    Get-Api '/task/store' Post $taskForm $auth | Out-Null
    $row = (Get-Api ("/task?name=$name") Get $null $auth).data | Where-Object { $_.name -eq $name } | Select-Object -First 1
    if (-not $row.id) { throw 'Smoke task was not created.' }
    try {
      Get-Api "/task/run/$($row.id)" Get $null $auth | Out-Null
      for ($i = 0; $i -lt 20; $i++) {
        $run = (Get-Api "/task/log?task_id=$($row.id)" Get $null $auth).data | Select-Object -First 1
        if ($run -and $run.status -ne 1) { break }
        Start-Sleep -Milliseconds 300
      }
      if (-not $run -or $run.status -ne 2 -or $run.result -notmatch $Expected) { throw "Smoke task protocol $Protocol did not finish successfully." }
      if ($DisableLog -and (-not $run.details_omitted -or $run.command -or $run.result)) { throw 'Compact execution history did not suppress command and output.' }
    } finally {
      Get-Api "/task/remove/$($row.id)" Post @{} $auth | Out-Null
    }
  }
  if ($RunTask) {
    Test-Task '2' 'echo gocron-compose-ok' 'gocron-compose-ok'
    Test-Task '1' 'http://scheduler:5920/api/install/status' '"data"\s*:\s*true'
    Write-Host 'Verified: Shell and HTTP task execution and persisted results.'
  }
  if ($CheckNewFeatures) {
    Test-Task '2' 'echo compact-fixture-output' '^$' $true
    $dashboard = Get-Api '/system/dashboard' Get $null $auth
    if (-not $dashboard.yesterday.date -or -not ($dashboard.recent_logins | Where-Object { $_.username -eq 'admin' })) { throw 'Dashboard did not display run date and login history.' }
    $audit = Get-Api '/system/operation-log' Get $null $auth
    if (-not ($audit.data | Where-Object { $_.actor -eq 'admin' -and $_.resource -eq 'task' -and $_.outcome -eq 'success' })) { throw 'Recent task actions were not audited.' }
    Write-Host 'Verified: compact task history and administration statistics endpoints.'
  }
  if ($CheckDashboardTrend) {
    $summary = Get-Api '/system/dashboard' Get $null $auth
    if (@($summary.trend).Count -ne 7) { throw 'Expected seven dashboard trend points.' }
    for ($index = 1; $index -lt 7; $index++) {
      if ([datetime]$summary.trend[$index].date -ne ([datetime]$summary.trend[$index - 1].date).AddDays(1)) { throw 'Dashboard trend dates are not consecutive.' }
    }
    $first = Get-Api '/system/operation-log' Get $null $auth
    if (@($first.data).Count -gt 20) { throw 'Audit page exceeded the server page size.' }
    if ($first.next_before_id) {
      $second = Get-Api "/system/operation-log?before_id=$($first.next_before_id)" Get $null $auth
      if (@($second.data).Count -gt 20 -or ($second.data | Where-Object { $_.id -ge $first.next_before_id })) { throw 'Audit cursor returned overlapping or oversized rows.' }
    }
    Write-Host 'Verified: seven consecutive trend dates and bounded audit cursor pages.'
  }
  Write-Host 'Verified: installation, administrator session, UI assets, TLS node connection.'
} finally { Pop-Location }

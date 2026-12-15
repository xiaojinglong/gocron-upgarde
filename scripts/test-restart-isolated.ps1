# Run with PowerShell and Docker; no Compose, bind mounts or published ports.
param([ValidateSet('5.7','8.4')][string]$MySQLVersion = '8.4')
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$name = 'gocron-restart-' + [guid]::NewGuid().ToString('N')
$image = "${name}:fixture"
$db = $app = $network = $null
$built = $false
$statusUrl = 'http://127.0.0.1:5920/api/install/status'

function Invoke-Docker {
    docker @args
    if ($LASTEXITCODE -ne 0) { throw "docker $($args[0]) failed (exit $LASTEXITCODE)" }
}

function Invoke-Sql([string]$Query) {
    Invoke-Docker exec -e MYSQL_PWD=fixture_pw $db mysql -h 127.0.0.1 -u fixture -D fixture -sN -e $Query
}

function Wait-Installed([bool]$Expected) {
    $deadline = [datetime]::UtcNow.AddSeconds(90)
    do {
        if ((Invoke-Docker inspect -f '{{.State.Running}}' $app) -ne 'true') { throw 'Scheduler exited' }
        $response = docker exec $app wget -T 2 -qO- $statusUrl
        if ($LASTEXITCODE -eq 0) {
            $result = $response | ConvertFrom-Json
            if ($result.code -ne 0 -or $result.data -isnot [bool] -or $result.data -ne $Expected) {
                throw "Expected installed=$Expected; got $response"
            }
            return
        }
        Start-Sleep -Seconds 1
    } while ([datetime]::UtcNow -lt $deadline)
    throw 'Scheduler API did not become ready'
}

function Get-SchedulerProcess {
    Invoke-Docker inspect -f '{{.State.Running}}/{{.HostConfig.RestartPolicy.Name}}/{{.RestartCount}}/{{.State.Pid}}/{{.State.StartedAt}}' $app
}

function Assert-Rows {
    $counts = Invoke-Sql @'
SELECT CONCAT((SELECT COUNT(*) FROM rt_user), '/', (SELECT COUNT(*) FROM rt_task), '/',
              (SELECT COUNT(*) FROM rt_user WHERE name='fixtureadmin' AND is_admin=1 AND status=1), '/',
              (SELECT COUNT(*) FROM rt_task WHERE name='restart-probe' AND status=1 AND deleted IS NULL));
'@
    if ($counts -ne '1/1/1/1') { throw "Unexpected user/task counts: $counts" }
    Write-Host 'Verified: 1 administrator, 1 enabled HTTP task.'
}

function Assert-Recovered {
    Wait-Installed $true
    Invoke-Docker exec $app test -f /app/conf/install.lock
    Assert-Rows
    $previous = Invoke-Sql 'SELECT COALESCE(MAX(id),0) FROM rt_task_log'
    $deadline = [datetime]::UtcNow.AddSeconds(25)
    do {
        $success = Invoke-Sql "SELECT COUNT(*) FROM rt_task_log WHERE id > $previous AND name='restart-probe' AND status=2"
        if ([int]$success -gt 0) {
            Write-Host 'Verified: installed API, install.lock and fresh successful scheduled execution.'
            return
        }
        Start-Sleep -Seconds 1
    } while ([datetime]::UtcNow -lt $deadline)
    throw 'No successful scheduled HTTP execution after recovery'
}

try {
    Invoke-Docker build -f "$PSScriptRoot/test-restart-isolated.Dockerfile" -t $image $repo
    $built = $true
    $network = Invoke-Docker network create --internal $name
    $db = Invoke-Docker run -d --network $name --network-alias db --restart=no `
        -e MYSQL_RANDOM_ROOT_PASSWORD=yes -e MYSQL_DATABASE=fixture -e MYSQL_USER=fixture -e MYSQL_PASSWORD=fixture_pw "mysql:$MySQLVersion"
    $app = Invoke-Docker run -d --network $name --restart=no $image
    Wait-Installed $false
    Invoke-Docker exec $db sh -ec 'for i in $(seq 1 90); do MYSQL_PWD=fixture_pw mysql -h 127.0.0.1 -u fixture -D fixture -e select\(1\) >/dev/null 2>&1 && exit 0; sleep 1; done; exit 1'
    $form = 'db_type=mysql&db_host=db&db_port=3306&db_username=fixture&db_password=fixture_pw&db_name=fixture&db_table_prefix=rt_' +
        '&admin_username=fixtureadmin&admin_password=FixturePass21&confirm_admin_password=FixturePass21&admin_email=fixture%40localhost.test'
    $install = Invoke-Docker exec $app wget -T 30 -qO- "--post-data=$form" http://127.0.0.1:5920/api/install/store
    if (($install | ConvertFrom-Json).code -ne 0) { throw "Install failed: $install" }
    Wait-Installed $true
    $unicodeTables = Invoke-Sql "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='fixture' AND table_collation LIKE 'utf8mb4%';"
    if ([int]$unicodeTables -lt 9) { throw 'Expected all GoCron tables to use utf8mb4.' }
    Write-Host "Verified: MySQL $MySQLVersion fresh install with $unicodeTables utf8mb4 tables."
    # Seed directly after API installation; no login token or CAPTCHA bypass needed.
    Invoke-Sql "INSERT INTO rt_task (name,spec,protocol,command,status,notify_status,created) VALUES ('restart-probe','*/2 * * * * *',1,'$statusUrl',1,0,NOW())"
    Assert-Rows

    Invoke-Docker stop $app $db | Out-Null
    Invoke-Docker start $app | Out-Null
    $process = Get-SchedulerProcess
    Start-Sleep -Seconds 15
    if ((Get-SchedulerProcess) -ne $process -or $process -notmatch '^true/no/0/[1-9]' -or
        (Invoke-Docker inspect -f '{{.State.Running}}' $db) -ne 'false') {
        throw "Cold startup failed while MySQL stopped: $process -> $(Get-SchedulerProcess)"
    }
    Write-Host "Alive after 15s without MySQL: $process"
    Invoke-Docker start $db | Out-Null
    Assert-Recovered
    if ((Get-SchedulerProcess) -ne $process) { throw 'Scheduler process changed during database recovery' }
    Write-Host 'Verified: same scheduler process recovered with restart policy off.'

    Invoke-Docker exec $app sh -ec 'test -s /app/conf/app.ini && test -s /app/conf/.version && mv /app/conf/install.lock /app/conf/fixture.saved'
    Invoke-Docker restart $app | Out-Null
    Assert-Recovered
    Write-Host 'Verified: missing install.lock restored without reinstall.'
} catch {
    if ($app) { docker logs --tail 30 $app }
    throw
} finally {
    if ($app) { docker rm -fv $app | Out-Null }
    if ($db) { docker rm -fv $db | Out-Null }
    if ($network) { docker network rm $network | Out-Null }
    if ($built) { docker image rm $image | Out-Null }
}

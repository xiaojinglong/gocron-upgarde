param([string]$EvidencePath, [ValidateSet('5.7','8.4')][string]$MySQLVersion = '8.4')

$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$name = 'gocron-cronload-' + [guid]::NewGuid().ToString('N').Substring(0, 12)
$networkCreated = $false
$databaseCreated = $false

function Assert-DockerSuccess([string]$Action) {
    if ($LASTEXITCODE -ne 0) { throw "$Action failed (Docker exit $LASTEXITCODE)" }
}

try {
    docker network create $name | Out-Null
    Assert-DockerSuccess 'Create isolated network'
    $networkCreated = $true
    docker run -d --name $name --network $name --network-alias load-db `
        -e 'MYSQL_ROOT_PASSWORD=load_fixture_root' -e 'MYSQL_DATABASE=gocron_load' `
        -e 'MYSQL_USER=load_fixture' -e 'MYSQL_PASSWORD=load_fixture_pw' "mysql:$MySQLVersion" | Out-Null
    Assert-DockerSuccess 'Start disposable MySQL'
    $databaseCreated = $true

    $deadline = [DateTime]::UtcNow.AddSeconds(90)
    do {
        try {
            $ErrorActionPreference = 'Continue'
            docker exec -e 'MYSQL_PWD=load_fixture_pw' $name mysql -h 127.0.0.1 -u load_fixture -D gocron_load -sN '--execute=select(1)' 2>&1 | Out-Null
        } finally {
            $ErrorActionPreference = 'Stop'
        }
        $databaseReady = $LASTEXITCODE -eq 0
        if (-not $databaseReady) { Start-Sleep -Seconds 1 }
    } while (-not $databaseReady -and [DateTime]::UtcNow -lt $deadline)
    if (-not $databaseReady) {
        docker logs $name
        throw 'Disposable MySQL did not become ready'
    }

    $run = @('run', '--rm', '--network', $name, '--mount', "type=bind,source=$repo,target=/workspace,readonly",
        '--mount', 'type=volume,source=gocron-load-test-go-cache,target=/root/.cache/go-build',
        '--mount', 'type=volume,source=gocron-load-test-go-mod,target=/go/pkg/mod',
        '-e', 'GOCRON_LOAD_TEST_DSN=load_fixture:load_fixture_pw@tcp(load-db:3306)/gocron_load?charset=utf8mb4&parseTime=true',
        'golang:1.27-alpine', 'sh', '-ec', 'exec 2>&1; go version; mkdir /tmp/src; cp -R /workspace/go.mod /workspace/go.sum /workspace/internal /tmp/src/; cd /tmp/src; go test -v -count=1 -timeout=120s ./internal/service -run ^TestCronLoad120$')
    if ($EvidencePath) {
        docker @run | Tee-Object -FilePath $EvidencePath
    } else {
        docker @run
    }
    Assert-DockerSuccess 'Run Go cron integration test'
} finally {
    if ($databaseCreated) { docker rm -f -v $name | Out-Null }
    if ($networkCreated) { docker network rm $name | Out-Null }
}

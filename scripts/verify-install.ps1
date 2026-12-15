# Prebuilt Linux/amd64 artifacts only. Run once per mode: pwsh ./scripts/verify-install.ps1 -Mode Release|Source
# No host ports, mounts, Compose services, login tokens or build tools.
param([Parameter(Mandatory)][ValidateSet('Release','Source')][string]$Mode)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
$repo = Split-Path -Parent $PSScriptRoot
$network = $db = $app = $node = $null
$base = 'http://127.0.0.1:5920'
$statusUrl = "$base/api/install/status"

function Invoke-Docker {
    docker @args
    if ($LASTEXITCODE -ne 0) { throw "docker $($args[0]) failed (exit $LASTEXITCODE)" }
}

function Get-Artifact([string]$Binary) {
    $path = if ($Mode -eq 'Release') { "release/$Binary-v1.5-linux-amd64.tar.gz" } else { ".local/install-source/bin/$Binary" }
    (Get-Item -LiteralPath (Join-Path $repo $path)).FullName
}

function New-Runtime([string]$Binary, [string]$File, [string]$NetworkName, [string]$Command) {
    # Stage only on first start, so a restart exercises the same installation.
    $stage = if ($Mode -eq 'Release') {
        'tar -xzf /input && test -x "$bin-linux-amd64/$bin" && cp "$bin-linux-amd64/$bin" "$bin"'
    } else {
        'cp /input "$bin" && chmod 700 "$bin"'
    }
    $startup = 'if command -v go || command -v node || command -v npm; then exit 1; fi; test $(id -u) != 0; ' +
        'if [ ! -f "$bin" ]; then ' + $stage + ' || exit 1; fi; ' + $Command
    $startup = $startup.Replace("`r", '')
    $id = Invoke-Docker create --network $NetworkName --user 65534:65534 -w /tmp -e "bin=$Binary" alpine:3.24 sh -ec $startup
    try {
        Invoke-Docker cp $File "${id}:/input"
        Invoke-Docker start $id | Out-Null
        return $id
    } catch {
        docker rm -fv $id | Out-Null
        throw
    }
}

function Invoke-Sql([string]$Query) {
    Invoke-Docker exec -e MYSQL_PWD=fixture_pw $db mysql -h 127.0.0.1 -u fixture -D fixture -sN -e $Query
}

function Assert-Installed([bool]$Expected) {
    $response = Invoke-Docker exec $app sh -ec 'for i in $(seq 1 45); do wget -T 2 -qO- "$1" && exit 0; sleep 1; done; exit 1' sh $statusUrl
    $status = $response | ConvertFrom-Json
    if ($status.code -ne 0 -or $status.data -isnot [bool] -or $status.data -ne $Expected) {
        throw "Expected installed=$Expected; got $response"
    }
    if ($Expected) {
        Invoke-Docker exec $app sh -ec 'test -s conf/app.ini && test -s conf/.version && test -f conf/install.lock'
        $admin = Invoke-Sql @'
SELECT COUNT(*) FROM vi_user WHERE name='fixtureadmin' AND email='fixture@localhost.test'
AND status=1 AND is_admin=1 AND password LIKE 'bcrypt-sha256:%';
'@
        if ($admin -ne '1') { throw 'Expected one active administrator with a hashed password' }
    }
}

function Assert-Web {
    $html = (Invoke-Docker exec $app wget -T 5 -qO- "$base/") -join "`n"
    $assets = [regex]::Matches($html, '(?:href|src)="(/public/static/[\w.-]+\.(?:js|css))"') | ForEach-Object { $_.Groups[1].Value }
    if ($html -notmatch '<div id="app"' -or !($assets -match '\.css$') -or !($assets -match '\.js$')) { throw 'Missing Vue root or generated assets' }
    foreach ($asset in $assets) {
        Invoke-Docker exec $app sh -ec 'wget -T 5 -qO /tmp/asset "$1"; test -s /tmp/asset; if grep -qi ''<!doctype html'' /tmp/asset; then exit 1; fi' sh "$base$asset"
    }
    $notice = (Invoke-Docker exec $app wget -T 5 -qO- "$base/public/NOTICE.txt") -join "`n"
    if ($notice -notmatch 'github.com/ouqiang/gocron') { throw 'Missing upstream attribution' }
    $captcha = Invoke-Docker exec $app wget -T 5 -qO- "$base/api/user/captcha" | ConvertFrom-Json
    if ($captcha.code -ne 0 -or !$captcha.data.id -or $captcha.data.expires_in -le 0 -or $captcha.data.image -notmatch '^data:image/png;base64,iVBORw0KGgo') {
        throw 'Expected CAPTCHA challenge with ID, expiry and PNG'
    }
    Write-Host "Verified Vue HTML, $($assets -join ', '), NOTICE and PNG CAPTCHA."
}

function Assert-Scheduled {
    $previous = Invoke-Sql 'SELECT COALESCE(MAX(id),0) FROM vi_task_log'
    for ($i = 0; $i -lt 25; $i++) {
        $row = Invoke-Sql "SELECT id,result FROM vi_task_log WHERE id > $previous AND name='http-probe' AND protocol=1 AND status=2 ORDER BY id DESC LIMIT 1"
        if ($row -match '^(\d+)\s+.*"data"\s*:\s*true') {
            Write-Host "Verified fresh scheduled HTTP result: $row"
            return
        }
        Start-Sleep -Seconds 1
    }
    throw "Expected scheduled HTTP response with installed=true; last successful row: $row"
}

$schedulerFile = Get-Artifact gocron
$nodeFile = Get-Artifact gocron-node
try {
    $name = 'gocron-verify-' + [guid]::NewGuid().ToString('N')
    $network = Invoke-Docker network create --internal $name
    $db = Invoke-Docker run -d --network $name --network-alias db -e MYSQL_RANDOM_ROOT_PASSWORD=yes `
        -e MYSQL_DATABASE=fixture -e MYSQL_USER=fixture -e MYSQL_PASSWORD=fixture_pw mysql:5.7
    $app = New-Runtime gocron $schedulerFile $name 'exec ./gocron web'
    $node = New-Runtime gocron-node $nodeFile none @'
umask 077; head -c32 /dev/urandom | base64 | tr '/+' '_-' | tr -d '=' > /tmp/fixture.key
export GOCRON_NODE_ID=1 GOCRON_NODE_KEY_FILE=/tmp/fixture.key
exec ./gocron-node -allow-insecure -s 127.0.0.1:5921
'@
    Invoke-Docker exec $node sh -ec 'for i in $(seq 1 10); do netstat -lnt | grep -F ''127.0.0.1:5921 '' && exit 0; sleep 1; done; exit 1'
    Write-Host "$Mode on Alpine without Go/Node.js: nonroot node listening on isolated loopback."
    Assert-Installed $false
    Invoke-Docker exec $db sh -ec 'for i in $(seq 1 90); do MYSQL_PWD=fixture_pw mysql -h 127.0.0.1 -u fixture -D fixture -e select\(1\) >/dev/null 2>&1 && exit 0; sleep 1; done; exit 1'
    $form = 'db_type=mysql&db_host=db&db_port=3306&db_username=fixture&db_password=fixture_pw&db_name=fixture&db_table_prefix=vi_' +
        '&admin_username=fixtureadmin&admin_password=FixturePass21&confirm_admin_password=FixturePass21&admin_email=fixture%40localhost.test'
    $response = Invoke-Docker exec $app wget -T 30 -qO- "--post-data=$form" "$base/api/install/store"
    if (($response | ConvertFrom-Json).code -ne 0) { throw "Installation failed: $response" }
    Assert-Installed $true
    $tables = Invoke-Sql "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema='fixture' AND table_collation LIKE 'utf8mb4%'"
    if ([int]$tables -lt 9) { throw 'Expected at least nine utf8mb4 tables' }
    Write-Host "Verified form installation, MySQL $(Invoke-Sql 'SELECT VERSION()'), $tables utf8mb4 tables, admin and config."
    Assert-Web
    # Never print a bootstrap secret. Re-running provisioning must not replace an existing identity.
    Invoke-Docker exec $app sh -ec './gocron provision-local-node >/dev/null'
    $beforeKey = Invoke-Sql "SELECT SHA2(node_key_ciphertext,256) FROM vi_host WHERE name='node'"
    Invoke-Docker exec $app sh -ec 'if ./gocron provision-local-node >/dev/null 2>&1; then exit 1; fi'
    if (!$beforeKey -or $beforeKey -ne (Invoke-Sql "SELECT SHA2(node_key_ciphertext,256) FROM vi_host WHERE name='node'")) { throw 'Existing identity was modified' }
    Write-Host 'Verified create-only provisioning; original identity retained.'
    # Seed only our disposable DB; restart to load the fixture, then restart again to prove recovery.
    Invoke-Sql "INSERT INTO vi_task (name,spec,protocol,command,status,notify_status,created) VALUES ('http-probe','*/2 * * * * *',1,'$statusUrl',1,0,NOW())"
    foreach ($iteration in 1,2) {
        Invoke-Docker restart $app | Out-Null
        Assert-Installed $true
        Assert-Scheduled
    }
    Write-Host "$Mode passed after two scheduler restarts."
} catch {
    foreach ($id in @($app,$node)) { if ($id) { docker logs --tail 15 $id } }
    throw
} finally {
    foreach ($id in @($app,$node,$db)) { if ($id) { docker rm -fv $id | Out-Null } }
    if ($network) { Invoke-Docker network rm $network | Out-Null }
}

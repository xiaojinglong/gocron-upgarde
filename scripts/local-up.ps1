# Starts an isolated local instance. Existing configuration and credentials are retained.
$ErrorActionPreference = 'Stop'
function Invoke-Native([string]$Program, [string[]]$Arguments) {
  & $Program @Arguments
  if ($LASTEXITCODE -ne 0) { throw "$Program failed with exit code $LASTEXITCODE" }
}
Push-Location (Join-Path $PSScriptRoot '..')
try {
  New-Item -ItemType Directory -Path .local -Force | Out-Null
  $envFile = '.local/compose.env'
  $project = if ($env:COMPOSE_PROJECT_NAME) { $env:COMPOSE_PROJECT_NAME } else { 'gocron-upgrade-local' }
  $existingVolumes = & docker volume ls -q --filter "label=com.docker.compose.project=$project"
  if ($LASTEXITCODE -ne 0) { throw 'Cannot check existing Compose storage.' }
  if ($existingVolumes -and (!(Test-Path $envFile) -or !(Test-Path '.local/pki/ready-v2'))) {
    throw 'Existing storage detected. Restore the matching .local configuration and PKI before continuing.'
  }
  if (-not (Test-Path $envFile)) {
    $bytes = New-Object byte[] 24
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    try { $rng.GetBytes($bytes) } finally { $rng.Dispose() }
    $random = [BitConverter]::ToString($bytes).Replace('-', '').ToLowerInvariant()
    Set-Content -LiteralPath $envFile -Value "GOCRON_DB_PASSWORD=$random" -Encoding ascii
  }
  if (-not (Test-Path '.local/pki/ready-v2')) {
    $ssl = (Get-Command openssl.exe -ErrorAction SilentlyContinue).Source
    if (-not $ssl) { $ssl = Join-Path $env:ProgramFiles 'Git/usr/bin/openssl.exe' }
    if (-not (Test-Path $ssl)) { throw 'OpenSSL is required (Git for Windows includes it).' }
    New-Item -ItemType Directory -Path '.local/pki/node','.local/pki/scheduler' -Force | Out-Null
    $ca = '.local/pki'
    @('[req]','distinguished_name=dn','[dn]','[ca_ext]','basicConstraints=critical,CA:TRUE','keyUsage=critical,keyCertSign,cRLSign','subjectKeyIdentifier=hash') | Set-Content -Encoding ascii "$ca/ca.cnf"
    Invoke-Native $ssl @('req','-x509','-newkey','rsa:3072','-nodes','-keyout',"$ca/ca.key",'-out',"$ca/ca.pem",'-days','365','-subj','/CN=GoCron Local CA','-config',"$ca/ca.cnf",'-extensions','ca_ext')
    foreach ($role in 'node','scheduler') {
      $rolePath = "$ca/$role"
      $usage = if ($role -eq 'node') { 'serverAuth' } else { 'clientAuth' }
      @('basicConstraints=critical,CA:FALSE','keyUsage=critical,digitalSignature,keyEncipherment',"extendedKeyUsage=$usage","subjectAltName=DNS:$role") | Set-Content -Encoding ascii "$ca/$role.ext"
      Invoke-Native $ssl @('req','-new','-newkey','rsa:2048','-nodes','-keyout',"$rolePath/key.pem",'-out',"$ca/$role.csr",'-subj',"/CN=$role")
      Invoke-Native $ssl @('x509','-req','-in',"$ca/$role.csr",'-CA',"$ca/ca.pem",'-CAkey',"$ca/ca.key",'-CAcreateserial','-days','180','-out',"$rolePath/cert.pem",'-extfile',"$ca/$role.ext")
      $purpose = if ($role -eq 'node') { 'sslserver' } else { 'sslclient' }
      Invoke-Native $ssl @('verify','-CAfile',"$ca/ca.pem",'-purpose',$purpose,"$rolePath/cert.pem")
      Copy-Item "$ca/ca.pem" "$rolePath/ca.pem"
    }
    Set-Content "$ca/ready-v2" -Value ready
  }
  $bundle = '.local/pki/bundle'
  New-Item -ItemType Directory -Path $bundle -Force | Out-Null
  if (-not (Test-Path "$bundle/ready")) {
    $ssl = (Get-Command openssl.exe -ErrorAction SilentlyContinue).Source
    if (-not $ssl) { $ssl = Join-Path $env:ProgramFiles 'Git/usr/bin/openssl.exe' }
    if (-not (Test-Path $ssl)) { throw 'OpenSSL is required for the bundle signer.' }
    @('[req]','distinguished_name=dn','[dn]','[ca_ext]','basicConstraints=critical,CA:TRUE,pathlen:0','keyUsage=critical,keyCertSign,cRLSign','extendedKeyUsage=serverAuth','subjectKeyIdentifier=hash') | Set-Content -Encoding ascii "$bundle/ca.cnf"
    Invoke-Native $ssl @('req','-x509','-newkey','ec','-pkeyopt','ec_paramgen_curve:prime256v1','-nodes','-keyout',"$bundle/ca.key",'-out',"$bundle/ca.pem",'-days','365','-subj','/CN=GoCron Node Bundle CA','-config',"$bundle/ca.cnf",'-extensions','ca_ext')
    Set-Content "$bundle/ready" -Value ready
  }
  Copy-Item '.local/pki/ca.pem' "$bundle/client-ca.pem" -Force
  Get-Content '.local/pki/ca.pem',"$bundle/ca.pem" | Set-Content '.local/pki/scheduler/ca.pem' -Encoding ascii
  Invoke-Native 'docker' @('compose','--env-file',$envFile,'up','-d','--build','--wait','scheduler')
  & (Join-Path $PSScriptRoot 'local-check.ps1') -PublicOnly
  $idFile = '.local/pki/node/signing-node-id'
  $keyFile = '.local/pki/node/signing-key'
  if ((Test-Path $idFile) -xor (Test-Path $keyFile)) { throw 'Incomplete node identity. Restore both files from backup.' }
  if (-not (Test-Path $idFile) -or -not (Test-Path $keyFile)) {
    $identity = & docker compose --env-file $envFile exec -T scheduler /app/gocron provision-local-node
    if ($LASTEXITCODE -ne 0) { throw 'Failed to provision local node signing identity.' }
    $parsed = [regex]::Match(($identity -join '').Trim(), '^([1-9][0-9]*) ([A-Za-z0-9_-]{43})$')
    if (-not $parsed.Success) { throw 'Local node provisioning returned an invalid identity.' }
    Set-Content -LiteralPath $keyFile -Value $parsed.Groups[2].Value -Encoding ascii
    Set-Content -LiteralPath $idFile -Value $parsed.Groups[1].Value -Encoding ascii
  }
  Invoke-Native 'docker' @('compose','--env-file',$envFile,'up','-d','--build','--wait','node')
  Write-Host 'Web: http://127.0.0.1:15920/'
} finally { Pop-Location }

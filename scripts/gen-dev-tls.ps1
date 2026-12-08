# Generates throw-away mTLS material for the local Docker stack (Windows).
# Outputs into the git-ignored infra/vault-tls and infra/vault-client-tls.
# Set $env:FORCE = "1" to overwrite. Development-only, world-readable keys.

$ErrorActionPreference = "Stop"

$rootDir = Split-Path -Parent $PSScriptRoot
$serverDir = if ($env:VAULT_TLS_DIR) { $env:VAULT_TLS_DIR } else { Join-Path $rootDir "infra/vault-tls" }
$clientDir = if ($env:VAULT_CLIENT_TLS_DIR) { $env:VAULT_CLIENT_TLS_DIR } else { Join-Path $rootDir "infra/vault-client-tls" }
$days = if ($env:DAYS) { $env:DAYS } else { "825" }
$force = $env:FORCE

$openssl = (Get-Command openssl -ErrorAction SilentlyContinue).Source
if (-not $openssl) {
    foreach ($candidate in @(
        "C:\Program Files\Git\usr\bin\openssl.exe",
        "C:\Program Files\Git\mingw64\bin\openssl.exe"
    )) {
        if (Test-Path $candidate) { $openssl = $candidate; break }
    }
}
if (-not $openssl) {
    throw "openssl is required but was not found on PATH or under Program Files\Git."
}

# A stale OPENSSL_CONF (often from a PostgreSQL ODBC install) makes every
# openssl call fail before it reads arguments.
if ($env:OPENSSL_CONF -and -not (Test-Path $env:OPENSSL_CONF)) {
    Remove-Item Env:OPENSSL_CONF
}

New-Item -ItemType Directory -Force -Path $serverDir, $clientDir | Out-Null

if ($force -ne "1" -and (Test-Path (Join-Path $serverDir "server.crt")) -and (Test-Path (Join-Path $clientDir "client.crt"))) {
    Write-Host "==> TLS material already exists in $serverDir and $clientDir (set FORCE=1 to regenerate)."
    exit 0
}

$workDir = Join-Path ([System.IO.Path]::GetTempPath()) ("accmis-tls-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $workDir | Out-Null
try {
    function Invoke-OpenSsl([string[]]$arguments) {
        & $openssl @arguments
        if ($LASTEXITCODE -ne 0) { throw "openssl failed: $($arguments -join ' ')" }
    }

    Write-Host "==> Generating development server CA and crypto-vault-rust server certificate..."
    Invoke-OpenSsl @("req", "-x509", "-newkey", "rsa:3072", "-nodes", "-sha256", "-days", $days,
        "-keyout", (Join-Path $workDir "server-ca.key"), "-out", (Join-Path $serverDir "server-ca.crt"),
        "-subj", "/CN=ACCMIS Development Vault Server CA")
    Invoke-OpenSsl @("req", "-newkey", "rsa:3072", "-nodes", "-sha256",
        "-keyout", (Join-Path $serverDir "server.key"), "-out", (Join-Path $workDir "server.csr"),
        "-subj", "/CN=crypto-vault-rust")

    $serverExt = Join-Path $workDir "server.ext"
    @"
basicConstraints = CA:FALSE
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = serverAuth
subjectAltName = DNS:crypto-vault-rust, DNS:localhost, IP:127.0.0.1, IP:::1
"@ | Set-Content -Encoding ascii $serverExt

    Invoke-OpenSsl @("x509", "-req", "-sha256", "-days", $days,
        "-in", (Join-Path $workDir "server.csr"),
        "-CA", (Join-Path $serverDir "server-ca.crt"), "-CAkey", (Join-Path $workDir "server-ca.key"), "-CAcreateserial",
        "-extfile", $serverExt, "-out", (Join-Path $serverDir "server.crt"))

    Write-Host "==> Generating development client CA and accmis-core-go client certificate..."
    Invoke-OpenSsl @("req", "-x509", "-newkey", "rsa:3072", "-nodes", "-sha256", "-days", $days,
        "-keyout", (Join-Path $workDir "client-ca.key"), "-out", (Join-Path $clientDir "client-ca.crt"),
        "-subj", "/CN=ACCMIS Development Vault Client CA")
    Invoke-OpenSsl @("req", "-newkey", "rsa:3072", "-nodes", "-sha256",
        "-keyout", (Join-Path $clientDir "client.key"), "-out", (Join-Path $workDir "client.csr"),
        "-subj", "/CN=accmis-core-go")

    $clientExt = Join-Path $workDir "client.ext"
    @"
basicConstraints = CA:FALSE
keyUsage = digitalSignature, keyEncipherment
extendedKeyUsage = clientAuth
"@ | Set-Content -Encoding ascii $clientExt

    Invoke-OpenSsl @("x509", "-req", "-sha256", "-days", $days,
        "-in", (Join-Path $workDir "client.csr"),
        "-CA", (Join-Path $clientDir "client-ca.crt"), "-CAkey", (Join-Path $workDir "client-ca.key"), "-CAcreateserial",
        "-extfile", $clientExt, "-out", (Join-Path $clientDir "client.crt"))

    Copy-Item -Force (Join-Path $clientDir "client-ca.crt") (Join-Path $serverDir "client-ca.crt")
    Copy-Item -Force (Join-Path $serverDir "server-ca.crt") (Join-Path $clientDir "server-ca.crt")

    Write-Host "==> Wrote development TLS material to:"
    Write-Host "    $serverDir"
    Write-Host "    $clientDir"
}
finally {
    Remove-Item -Recurse -Force $workDir -ErrorAction SilentlyContinue
}

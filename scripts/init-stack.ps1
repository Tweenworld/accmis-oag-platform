# Bootstraps the local stack after `docker compose up` (Windows PowerShell):
# Keycloak's database, the application role password and the SeaweedFS bucket.
# Safe to run twice. See scripts/init-stack.sh for the detailed notes.

$ErrorActionPreference = "Stop"

$rootDir = Split-Path -Parent $PSScriptRoot
Set-Location $rootDir

$appDbPassword = if ($env:APP_DB_PASSWORD) { $env:APP_DB_PASSWORD } else { "dev_app_rls_secret" }
$pgPassword = if ($env:POSTGRES_SUPERUSER_PASSWORD) { $env:POSTGRES_SUPERUSER_PASSWORD } else { "dev_sovereign_pg18_secret" }
$bucket = if ($env:SEAWEED_WORM_BUCKET) { $env:SEAWEED_WORM_BUCKET } else { "accmis-sec106b-worm" }

function Invoke-Psql {
    param([string]$Sql, [string[]]$Extra = @())
    $Sql | & docker compose -f docker-compose.yml exec -T -e "PGPASSWORD=$pgPassword" postgres `
        psql -U postgres -d accmis_sovereign -v ON_ERROR_STOP=1 @Extra
    if ($LASTEXITCODE -ne 0) { throw "psql failed: $Sql" }
}

Write-Host "==> Waiting for PostgreSQL readiness..."
$ready = $false
for ($i = 0; $i -lt 30; $i++) {
    & docker compose -f docker-compose.yml exec -T postgres pg_isready -U postgres -d accmis_sovereign *> $null
    if ($LASTEXITCODE -eq 0) { $ready = $true; break }
    Start-Sleep -Seconds 1
}
if (-not $ready) { throw "PostgreSQL did not become ready within 30s." }

Write-Host "==> Ensuring keycloak_iam database exists (idempotent)..."
$exists = (& docker compose -f docker-compose.yml exec -T -e "PGPASSWORD=$pgPassword" postgres `
    psql -U postgres -d accmis_sovereign -tAc "SELECT 1 FROM pg_database WHERE datname = 'keycloak_iam'").Trim()
if ($LASTEXITCODE -ne 0) { throw "psql failed while checking keycloak_iam." }
if ($exists -eq "1") {
    Write-Host "    keycloak_iam already exists."
}
else {
    Invoke-Psql "CREATE DATABASE keycloak_iam;" | Out-Host
    Write-Host "    keycloak_iam created."
}

Write-Host "==> Provisioning accmis_app_user password from APP_DB_PASSWORD..."
Invoke-Psql "ALTER ROLE accmis_app_user WITH PASSWORD :'app_pw';" @("-v", "app_pw=$appDbPassword") | Out-Null
Write-Host "    accmis_app_user password aligned."

function Get-BucketList {
    & docker compose -f docker-compose.yml exec -T seaweedfs wget -qO- http://127.0.0.1:8333/ 2>$null
}

Write-Host "==> Ensuring SeaweedFS bucket '$bucket' exists (idempotent)..."
$listed = $false
for ($i = 0; $i -lt 30; $i++) {
    & docker compose -f docker-compose.yml exec -T seaweedfs wget -q -O /dev/null http://127.0.0.1:9333/cluster/status *> $null
    if ($LASTEXITCODE -eq 0) { $listed = $true; break }
    Start-Sleep -Seconds 1
}
if (-not $listed) { throw "SeaweedFS master did not become ready within 30s." }

$current = Get-BucketList
if ($current -match [regex]::Escape($bucket)) {
    Write-Host "    Bucket already exists."
}
else {
    & docker compose -f docker-compose.yml exec -T seaweedfs sh -c "wget -qO- --method=PUT http://127.0.0.1:8333/$bucket >/dev/null"
    if ($LASTEXITCODE -ne 0) { throw "bucket creation failed" }
    Write-Host "    Bucket created."
}

Write-Warning "SeaweedFS 3.85 does not support S3 Object Lock or retention; the local WORM bucket is not immutable."
Write-Warning "OpenBao runs in dev mode (in-memory state, fixed root token, keys lost on recreation)."

# Demo realm persona passwords (Slice 3a). The realm import creates synthetic users without
# credentials; the password comes from DEMO_PERSONA_PASSWORD (>= 12 chars) and is set through the
# Keycloak Admin API from inside the container. Nothing is written to disk or committed.
$demoPersonaPassword = $env:DEMO_PERSONA_PASSWORD
$demoRealm = if ($env:DEMO_REALM) { $env:DEMO_REALM } else { "acc-demo" }
$kcAdminPassword = if ($env:KEYCLOAK_ADMIN_PASSWORD) { $env:KEYCLOAK_ADMIN_PASSWORD } else { "dev_kc_admin_secret" }

if (-not $demoPersonaPassword -or $demoPersonaPassword.Length -lt 12) {
    Write-Warning "DEMO_PERSONA_PASSWORD is unset or shorter than 12; demo personas stay disabled."
}
else {
    Write-Host "==> Provisioning demo persona passwords in realm '$demoRealm'..."
    function Invoke-Kcadm {
        param([string[]]$KcArgs)
        & docker compose -f docker-compose.yml exec -T keycloak /opt/keycloak/bin/kcadm.sh @KcArgs
    }

    $kcReady = $false
    for ($i = 0; $i -lt 60; $i++) {
        Invoke-Kcadm @("config", "credentials", "--server", "http://localhost:8080", "--realm", "master", "--user", "admin", "--password", $kcAdminPassword) *> $null
        if ($LASTEXITCODE -eq 0) { $kcReady = $true; break }
        Start-Sleep -Seconds 2
    }

    if (-not $kcReady) {
        Write-Warning "Keycloak admin endpoint did not become ready; personas not provisioned."
    }
    else {
        foreach ($user in @("demo-clerk", "demo-advocate", "demo-counsel", "demo-mediator", "demo-supervisor")) {
            Invoke-Kcadm @("set-password", "-r", $demoRealm, "--username", $user, "--new-password", $demoPersonaPassword) *> $null
            if ($LASTEXITCODE -eq 0) { Write-Host "    $user password set." }
            else { Write-Warning "    $user set-password failed (is the demo realm imported?)." }
        }
    }
}

Write-Host "==> Infrastructure bootstrap complete."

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
    "s3.bucket.list" | & docker compose -f docker-compose.yml exec -T seaweedfs `
        weed shell -master=127.0.0.1:9333 -filer=127.0.0.1:8888 2>$null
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
if ($current -match "(^|\s)$([regex]::Escape($bucket))(\s|$)") {
    Write-Host "    Bucket already exists."
}
else {
    "s3.bucket.create -name $bucket" | & docker compose -f docker-compose.yml exec -T seaweedfs `
        weed shell -master=127.0.0.1:9333 -filer=127.0.0.1:8888 | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "bucket creation failed" }
    Write-Host "    Bucket created."
}

Write-Warning "SeaweedFS 3.85 does not support S3 Object Lock or retention; the local WORM bucket is not immutable."
Write-Warning "OpenBao runs in dev mode (in-memory state, fixed root token, keys lost on recreation)."

Write-Host "==> Infrastructure bootstrap complete."

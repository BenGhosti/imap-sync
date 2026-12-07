#Requires -Version 5.1
<#
.SYNOPSIS
    Mint a Zoho Mail refresh token for imap-sync and verify it.

.DESCRIPTION
    Exchanges a Self Client grant code for a refresh token, verifies the token
    against the Zoho Mail API, writes the credentials to a local file and puts
    the refresh token on the clipboard.

    Secrets are masked on the console: the script never prints the client
    secret or the full refresh token. The generated file is readable by the
    current Windows user only.

    Workflow:
      1. Zoho API console (api-console.zoho.<dc>) -> Self Client
      2. Generate Code with the scopes below, duration 10 minutes
      3. Download the JSON (or copy the code)
      4. Run this script

.PARAMETER DataCentre
    Zoho region: eu, com, in, com.au, jp, ca, sa, ae, cn. Default: eu.
    Must match the region where the Self Client was created.

.PARAMETER JsonPath
    Path to the downloaded self_client*.json. Default: newest match in
    %USERPROFILE%\Downloads.

.PARAMETER OutFile
    Where to write the credentials. Default: %USERPROFILE%\Downloads\zoho-access.txt

.EXAMPLE
    .\scripts\zoho-token.ps1 -DataCentre eu

.EXAMPLE
    .\scripts\zoho-token.ps1 -DataCentre com -JsonPath .\self_client.json
#>
param(
    [ValidateSet('eu', 'com', 'in', 'com.au', 'jp', 'ca', 'sa', 'ae', 'cn')]
    [string]$DataCentre = 'eu',
    [string]$JsonPath = '',
    [string]$OutFile = ''
)

$ErrorActionPreference = 'Stop'

$Scopes = 'ZohoMail.accounts.READ,ZohoMail.folders.READ,ZohoMail.messages.READ'

function Mask([string]$value) {
    if (-not $value) { return '***' }
    if ($value.Length -le 16) { return '***' }
    return $value.Substring(0, 8) + '...' + $value.Substring($value.Length - 4)
}

function Fail([string]$message) {
    Write-Host "ERROR: $message" -ForegroundColor Red
    exit 1
}

if (-not $JsonPath) {
    $downloads = Join-Path $env:USERPROFILE 'Downloads'
    $candidate = Get-ChildItem $downloads -Filter 'self_client*.json' -ErrorAction SilentlyContinue |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    if (-not $candidate) {
        Fail "No self_client*.json in $downloads. Pass -JsonPath or enter the credentials manually."
    }
    $JsonPath = $candidate.FullName
}
if (-not (Test-Path $JsonPath)) { Fail "File not found: $JsonPath" }
Write-Host "JSON: $JsonPath"

$json = Get-Content $JsonPath -Raw | ConvertFrom-Json
$clientId = ([string]$json.client_id).Trim()
$clientSecret = ([string]$json.client_secret).Trim()
if (-not $clientId -or -not $clientSecret) {
    Fail "The JSON does not contain client_id / client_secret."
}
Write-Host "Client ID: $(Mask $clientId)"

$code = ([string]$json.code).Trim()
$expiresAt = $null
if ($json.expiry_time) {
    $expiresAt = [DateTimeOffset]::FromUnixTimeMilliseconds([int64]$json.expiry_time).LocalDateTime
}
if ($code -and $expiresAt -and $expiresAt -gt (Get-Date)) {
    Write-Host "Using the grant code from the JSON (valid until $($expiresAt.ToString('HH:mm:ss')))." -ForegroundColor Cyan
} else {
    if ($expiresAt) {
        Write-Host "The code in the JSON expired at $($expiresAt.ToString('HH:mm:ss'))." -ForegroundColor Yellow
    }
    Write-Host "Create a new code: Self Client -> Generate Code -> $Scopes -> 10 minutes."
    $code = (Read-Host 'Grant code').Trim()
}
if (-not $code) { Fail 'No grant code.' }

$tokenUrl = "https://accounts.zoho.$DataCentre/oauth/v2/token"

Write-Host "Exchanging the code for a refresh token (data centre $DataCentre) ..."
try {
    $token = Invoke-RestMethod -Method Post -Uri $tokenUrl `
        -ContentType 'application/x-www-form-urlencoded' -Body @{
            grant_type    = 'authorization_code'
            client_id     = $clientId
            client_secret = $clientSecret
            code          = $code
        }
} catch {
    Fail ("Token request failed: " + $_.ErrorDetails.Message)
}
if (-not $token.refresh_token) {
    Fail ("No refresh_token in the response: " + ($token | ConvertTo-Json -Compress))
}

Write-Host 'Verifying the refresh token ...'
try {
    $access = Invoke-RestMethod -Method Post -Uri $tokenUrl `
        -ContentType 'application/x-www-form-urlencoded' -Body @{
            grant_type    = 'refresh_token'
            client_id     = $clientId
            client_secret = $clientSecret
            refresh_token = $token.refresh_token
        }
    $accounts = Invoke-RestMethod -Uri "https://mail.zoho.$DataCentre/api/accounts" `
        -Headers @{ Authorization = "Zoho-oauthtoken $($access.access_token)" }
} catch {
    Fail ("Verification failed: " + $_.ErrorDetails.Message)
}
if (-not $accounts.data -or $accounts.data.Count -eq 0) {
    Fail 'The token works but the API returned no mail account.'
}
$mailbox = $accounts.data[0].primaryEmailAddress

if (-not $OutFile) {
    $OutFile = Join-Path (Join-Path $env:USERPROFILE 'Downloads') 'zoho-access.txt'
}
$content = @"
imap-sync - Zoho Mail API credentials
Generated:      $(Get-Date -Format 'yyyy-MM-dd HH:mm:ss')

Data centre:    $DataCentre
Client ID:      $clientId
Client secret:  $clientSecret
Refresh token:  $($token.refresh_token)

Form in imap-sync (Accounts -> Add account):
  Source type      = Zoho Mail API (Free plan, OAuth)
  Zoho data centre = $DataCentre
  Client ID        = as above
  Client secret    = as above
  Refresh token    = as above
  Sync interval    = 1440 (daily)

Delete this file after the account is created.
"@
$content | Set-Content -Path $OutFile -Encoding ascii
if ($IsWindows -or $env:OS -eq 'Windows_NT') {
    icacls $OutFile /inheritance:r /grant:r "$($env:USERNAME):F" | Out-Null
}
Set-Clipboard -Value $token.refresh_token

Write-Host ''
Write-Host "OK: the token works. Mailbox = $mailbox" -ForegroundColor Green
Write-Host "Credentials written to: $OutFile" -ForegroundColor Green
Write-Host "Refresh token: $(Mask $token.refresh_token)  (also on the clipboard)" -ForegroundColor Green
Write-Host 'Delete the self_client*.json and the generated file after the account is created.'

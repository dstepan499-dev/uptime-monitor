param([string]$BaseUrl = 'http://127.0.0.1:18089')
$ErrorActionPreference = 'Stop'
$a = New-Object Microsoft.PowerShell.Commands.WebRequestSession
$b = New-Object Microsoft.PowerShell.Commands.WebRequestSession
$headers = @{'X-Requested-With'='UptimeMonitor'}
function Assert($condition, $message) { if (-not $condition) { throw $message } }
function Get-Json($path, $session) { Invoke-RestMethod -Uri ($BaseUrl + $path) -WebSession $session }
function Post-Json($path, $body, $session) {
    Invoke-RestMethod -Method Post -Uri ($BaseUrl + $path) -WebSession $session -Headers $headers -ContentType 'application/json' -Body ($body | ConvertTo-Json)
}
$health = Get-Json '/healthz' $a
Assert ($health.status -eq 'ok') 'Health check failed'
$guest = Get-Json '/api/v1/auth/me' $a
Assert $guest.user.guest 'Expected guest session'
$null = Get-Json '/api/v1/auth/me' $b
$site = Post-Json '/api/v1/websites' @{name='Smoke test';url='https://example.com';interval_seconds=60;timeout_seconds=5} $a
Assert ($site.id -gt 0) 'Monitor was not created'
$foreign = Invoke-RestMethod -Uri ($BaseUrl + '/api/v1/websites') -WebSession $b
Assert (@($foreign | Where-Object { $null -ne $_ }).Count -eq 0) 'Guest data leaked'
try { $null = Get-Json ('/api/v1/websites/' + $site.id + '/logs') $b; throw 'Foreign history was accessible' }
catch { if (-not $_.Exception.Response -or [int]$_.Exception.Response.StatusCode -ne 404) { throw } }
$email = 'smoke-' + [guid]::NewGuid().ToString('N') + '@example.com'
$null = Post-Json '/api/v1/auth/register' @{email=$email;password='isolated-smoke-password'} $a
$account = Get-Json '/api/v1/auth/me' $a
Assert (-not $account.user.guest -and $account.user.email -eq $email) 'Registration failed'
$sites = Invoke-RestMethod -Uri ($BaseUrl + '/api/v1/websites') -WebSession $a
Assert ($sites.Count -eq 1 -and $sites[0].id -eq $site.id) 'Registration lost guest monitor'
$null = Post-Json '/api/v1/auth/logout' @{} $a
$fresh = Get-Json '/api/v1/auth/me' $a
Assert $fresh.user.guest 'Logout did not start a new guest workspace'
$null = Post-Json '/api/v1/auth/login' @{email=$email;password='isolated-smoke-password'} $a
$sites = Invoke-RestMethod -Uri ($BaseUrl + '/api/v1/websites') -WebSession $a
Assert ($sites.Count -eq 1 -and $sites[0].id -eq $site.id) 'Login lost account monitor'
Write-Output 'Live HTTP smoke passed: guest isolation, private history, registration preservation, logout and login.'
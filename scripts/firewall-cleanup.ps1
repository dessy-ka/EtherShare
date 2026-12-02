#Requires -RunAsAdministrator
<#
.SYNOPSIS
    Removes EtherShare development firewall rules.
#>

$ErrorActionPreference = "Stop"

$ruleNames = @(
    "EtherShare - TCP Peer Listener (45876)",
    "EtherShare - UDP Discovery Fallback (45877)"
)

foreach ($name in $ruleNames) {
    $existing = Get-NetFirewallRule -DisplayName $name -ErrorAction SilentlyContinue
    if ($existing) {
        Remove-NetFirewallRule -DisplayName $name
        Write-Host "✓ Removed: $name" -ForegroundColor Green
    } else {
        Write-Host "- Not found: $name" -ForegroundColor Gray
    }
}

Write-Host ""
Write-Host "EtherShare firewall rules cleaned up." -ForegroundColor Cyan

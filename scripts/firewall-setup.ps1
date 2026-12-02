#Requires -RunAsAdministrator
<#
.SYNOPSIS
    Creates Windows Defender Firewall rules for EtherShare development testing.

.DESCRIPTION
    Registers application-specific inbound rules scoped to:
    - The EtherShare executable
    - The selected Ethernet interface
    - Link-local peer address ranges only

    These rules are for controlled development testing only.
    The production installer should manage rules idempotently.

.PARAMETER ExePath
    Path to the EtherShare executable.

.PARAMETER AdapterAlias
    The InterfaceAlias of the Ethernet adapter (e.g., "Ethernet", "Ethernet 2").
    Use Get-NetAdapter to find the correct alias.

.EXAMPLE
    .\firewall-setup.ps1 -ExePath ".\build\bin\ethershare.exe" -AdapterAlias "Ethernet"
#>

param(
    [Parameter(Mandatory = $true)]
    [string]$ExePath,

    [Parameter(Mandatory = $false)]
    [string]$AdapterAlias = "Ethernet"
)

$ErrorActionPreference = "Stop"

# Resolve full path
$exe = (Resolve-Path $ExePath).Path
Write-Host "Executable: $exe"
Write-Host "Adapter:    $AdapterAlias"

# Link-local address ranges for remote peers
$linkLocalPeers = @("169.254.0.0/16", "fe80::/10")

# Rule names (used for idempotent create/update)
$rules = @(
    @{
        DisplayName  = "EtherShare - TCP Peer Listener (45876)"
        Protocol     = "TCP"
        LocalPort    = 45876
        Description  = "Allows inbound TCP connections for EtherShare peer file transfer sessions."
    },
    @{
        DisplayName  = "EtherShare - UDP Discovery Fallback (45877)"
        Protocol     = "UDP"
        LocalPort    = 45877
        Description  = "Allows inbound UDP discovery beacons for EtherShare peer discovery fallback."
    }
)

foreach ($rule in $rules) {
    # Remove existing rule if present
    $existing = Get-NetFirewallRule -DisplayName $rule.DisplayName -ErrorAction SilentlyContinue
    if ($existing) {
        Write-Host "Updating existing rule: $($rule.DisplayName)"
        Remove-NetFirewallRule -DisplayName $rule.DisplayName
    }

    Write-Host "Creating rule: $($rule.DisplayName)"
    New-NetFirewallRule `
        -DisplayName $rule.DisplayName `
        -Description $rule.Description `
        -Direction Inbound `
        -Action Allow `
        -Program $exe `
        -Protocol $rule.Protocol `
        -LocalPort $rule.LocalPort `
        -Profile Any `
        -InterfaceAlias $AdapterAlias `
        -RemoteAddress $linkLocalPeers `
        -Enabled True | Out-Null

    Write-Host "  ✓ Created successfully" -ForegroundColor Green
}

Write-Host ""
Write-Host "Firewall rules configured for EtherShare development." -ForegroundColor Cyan
Write-Host "Adapter: $AdapterAlias | Remote peers: $($linkLocalPeers -join ', ')" -ForegroundColor Gray

# Verify rules
Write-Host ""
Write-Host "Verification:" -ForegroundColor Yellow
foreach ($rule in $rules) {
    $r = Get-NetFirewallRule -DisplayName $rule.DisplayName -ErrorAction SilentlyContinue
    if ($r -and $r.Enabled -eq 'True') {
        Write-Host "  ✓ $($rule.DisplayName) - ACTIVE" -ForegroundColor Green
    } else {
        Write-Host "  ✗ $($rule.DisplayName) - MISSING OR DISABLED" -ForegroundColor Red
    }
}

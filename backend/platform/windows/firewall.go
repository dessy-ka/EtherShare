//go:build windows

package windows

import (
	"fmt"
	"os/exec"
	"strings"
)

// FirewallRuleStatus describes the state of an EtherShare Windows Defender Firewall rule.
type FirewallRuleStatus struct {
	Name    string `json:"name"`
	Port    int    `json:"port"`
	Proto   string `json:"proto"`
	Active  bool   `json:"active"`
	Details string `json:"details,omitempty"`
}

// CheckFirewallRules inspects whether the expected EtherShare inbound rules exist and are enabled.
// This runs without elevation.
func CheckFirewallRules() []FirewallRuleStatus {
	rules := []FirewallRuleStatus{
		{Name: "EtherShare - TCP Peer Listener (45876)", Port: 45876, Proto: "TCP"},
		{Name: "EtherShare - UDP Discovery Fallback (45877)", Port: 45877, Proto: "UDP"},
	}

	for i := range rules {
		psCmd := fmt.Sprintf(
			`Get-NetFirewallRule -DisplayName '%s' -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Enabled`,
			rules[i].Name,
		)
		out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", psCmd).Output()
		if err != nil {
			rules[i].Active = false
			rules[i].Details = "Rule not found or inaccessible"
			continue
		}
		trimmed := strings.TrimSpace(string(out))
		if strings.EqualFold(trimmed, "True") {
			rules[i].Active = true
			rules[i].Details = "Enabled"
		} else if trimmed == "" {
			rules[i].Active = false
			rules[i].Details = "Rule not registered"
		} else {
			rules[i].Active = false
			rules[i].Details = "Disabled"
		}
	}

	return rules
}

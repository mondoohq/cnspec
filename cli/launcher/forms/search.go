// Copyright Mondoo, Inc. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package forms

import (
	"slices"
	"strings"
	"unicode"
)

// titles names connectors whose description does not start with a usable
// product name.
var titles = map[string]string{
	"local": "This computer", "device": "Block device", "filesystem": "File system",
	"ssh": "SSH", "winrm": "WinRM", "vagrant": "Vagrant", "container": "Container",
	"k8s": "Kubernetes", "opentofu": "OpenTofu", "terraform": "Terraform",
	"iac": "Infrastructure as code", "host": "HTTP(S) host", "ipinfo": "ipinfo.io",
	"nmap": "Nmap", "networkdiscovery": "Network discovery", "ciscocatalyst": "Cisco Catalyst",
	"cisco": "Cisco IOS XE, IOS XR, NX-OS", "mcp": "MCP server", "sbom": "SBOM",
	"depsdev": "deps.dev", "mondoo": "Mondoo Platform", "huggingface": "Hugging Face",
	"ibmi": "IBM i", "ibmz": "IBM Z", "mongo": "MongoDB", "mysqldb": "MySQL",
	"postgresdb": "PostgreSQL", "redisdb": "Redis", "oracledb": "Oracle Database",
	"aoscx": "Aruba AOS-CX", "bigip": "F5 BIG-IP", "ms365": "Microsoft 365",
	"activedirectory": "Active Directory", "gcp": "Google Cloud", "oci": "Oracle Cloud",
	"atlassian": "Atlassian", "azuredevops": "Azure DevOps", "apic": "Cisco APIC",
	"checkpoint": "Check Point", "netscaler": "NetScaler", "redfish": "Redfish",
	"claude": "Claude", "mssql": "SQL Server", "vcd": "VMware Cloud Director",
	"vsphere": "VMware vSphere", "proxmox": "Proxmox VE", "nutanix": "Nutanix",
	"hcp": "HashiCorp Cloud", "vault": "HashiCorp Vault", "panos": "PAN-OS",
	"junos": "Junos OS", "fortios": "FortiOS", "arista": "Arista EOS",
	"mikrotik": "MikroTik", "unifi": "UniFi", "meraki": "Cisco Meraki", "opcua": "OPC UA", "jamf": "Jamf Pro",
	"cloudformation": "CloudFormation", "docker": "Docker", "vllm": "vLLM", "dropbox": "Dropbox", "bicep": "Bicep", "alicloud": "Alibaba Cloud",
	"equinix": "Equinix Metal", "salesforce": "Salesforce", "sapbtp": "SAP BTP", "google-workspace": "Google Workspace",
}

// Title is the product name a connector is known by: from titles, or
// the leading capitalised words of its description ("an AWS account" → AWS).
func (c Connector) Title() string {
	if t, ok := titles[c.Name]; ok {
		return t
	}
	s := c.Short
	for _, p := range []string{"a remote ", "an ", "a "} {
		s = strings.TrimPrefix(s, p)
	}
	var words []string
	for _, w := range strings.Fields(s) {
		if r := []rune(w)[0]; !unicode.IsUpper(r) && !unicode.IsDigit(r) {
			break
		}
		words = append(words, w)
	}
	if len(words) == 0 || len(words) > 3 {
		return c.Name
	}
	return strings.Join(words, " ")
}

// Search returns the indexes of the connectors matching query, best first.
// Every word of the query has to match somewhere; a word scores highest
// as the connector's exact name, then as a prefix of a name, then inside a
// name, then in the provider, description or category, and lowest as a
// scattered subsequence of a name. extra, when set, gives a connector more
// names; tie orders equal scores, catalog order when nil.
func Search(cs []Connector, query string, extra func(i int) []string, tie func(a, b int) int) []int {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return nil
	}
	type match struct{ i, score int }
	var hits []match
	for i, c := range cs {
		var more []string
		if extra != nil {
			more = extra(i)
		}
		total := 0
		for _, w := range words {
			s := score(c, w, more)
			if s == 0 {
				total = 0
				break
			}
			total += s
		}
		if total > 0 {
			hits = append(hits, match{i, total})
		}
	}
	slices.SortStableFunc(hits, func(a, b match) int {
		if a.score != b.score || tie == nil {
			return b.score - a.score
		}
		return tie(a.i, b.i)
	})
	out := make([]int, len(hits))
	for i, h := range hits {
		out[i] = h.i
	}
	return out
}

func score(c Connector, w string, extra []string) int {
	names := append(append([]string{c.Name, c.Title()}, c.Aliases...), extra...)
	best := 0
	for _, n := range names {
		n = strings.ToLower(n)
		switch {
		case n == w:
			best = max(best, 1000)
		case strings.HasPrefix(n, w):
			best = max(best, 800-min(len(n)-len(w), 100))
		case wordPrefix(n, w):
			best = max(best, 600)
		case strings.Contains(n, w):
			best = max(best, 500)
		}
	}
	if best > 0 {
		return best
	}
	switch {
	case strings.Contains(strings.ToLower(c.Provider), w):
		return 400
	case wordPrefix(strings.ToLower(c.Short), w):
		return 300
	case strings.Contains(strings.ToLower(c.Short), w), strings.Contains(strings.ToLower(c.Category), w):
		return 200
	}
	for _, n := range names[:2] {
		if s := subsequence(strings.ToLower(n), w); s > 0 {
			best = max(best, s)
		}
	}
	return best
}

// wordPrefix reports whether a word of s, other than the first, starts with w.
func wordPrefix(s, w string) bool {
	words := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '-' || r == '(' || r == '/' })
	for _, x := range words[min(1, len(words)):] {
		if strings.HasPrefix(x, w) {
			return true
		}
	}
	return false
}

// subsequence scores w as a scattered subsequence of s (typos aside, how
// "gwsp" finds google-workspace): 100 less the gaps, or 0.
func subsequence(s, w string) int {
	if len(w) < 3 {
		return 0
	}
	gaps, j := 0, 0
	for i := 0; i < len(s) && j < len(w); i++ {
		if s[i] == w[j] {
			j++
		} else if j > 0 {
			gaps++
		}
	}
	if j < len(w) {
		return 0
	}
	return max(100-gaps*5, 10)
}

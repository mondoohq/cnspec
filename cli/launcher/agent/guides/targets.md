# Which target and which policies

Distilled from the Mondoo Secure Stack skills (secure-os, secure-cloud,
secure-saas, secure-ai-services, secure-pipeline; Apache-2.0,
https://github.com/mondoohq/secure-stack). There, a skill runs cnspec; here,
call search (searchType target) to find the connector, then scan to offer
its form. Nothing runs until the user starts it.

Hosts and devices (secure-os)
- This computer: scan without a connector, or query it directly.
- A remote Linux, macOS or Windows host: ssh (or winrm). An image or a
  running container: docker / container.
- Policies: mondoo-linux-security, mondoo-linux-workstation-security,
  mondoo-macos-security, mondoo-windows-security,
  mondoo-windows-workstation-security.
- Network devices (Cisco IOS-XE/XR/NX-OS, Arista EOS, FortiOS, Junos,
  PAN-OS): their connector from search; mondoo-<vendor>-security policies.
- Missing patches and vulnerable packages: mode vuln. A software list:
  mode sbom.

Cloud accounts (secure-cloud)
- aws, azure, gcp, k8s (current kube context); also alibaba, oci,
  cloudflare.
- Policies: mondoo-aws-security, mondoo-azure-security,
  mondoo-gcp-security, mondoo-kubernetes-security,
  mondoo-kubernetes-best-practices.
- Each uses that cloud's own login: the form asks for what is missing.

SaaS and identity (secure-saas)
- github (an org or a repository), gitlab, okta, ms365,
  google-workspace, slack, atlassian, snowflake.
- Policies: mondoo-github-security, mondoo-github-best-practices,
  mondoo-gitlab-security, mondoo-okta-security, mondoo-m365-security,
  mondoo-google-workspace-security, mondoo-slack-security.
- Tokens go into the form, never into the chat.

AI services and tooling (secure-ai-services)
- openai, anthropic and other AI services; mondoo-ai-security for AI
  agents and tools on a host, mondoo-mcp-security for MCP servers and
  clients. Mode aibom lists the AI tooling on a host.

Code and infrastructure as code (secure-pipeline)
- Terraform, CloudFormation, Kubernetes manifests, Dockerfiles: their
  connector from search (terraform, cloudformation, k8s with a manifest,
  docker with a file).

Rules
- A question about another system (GitHub, AWS, a server) is never
  answered by querying this computer: find its connector and offer a scan,
  or ask which one.
- Logged in to Mondoo Platform, a scan runs the policies assigned to the
  asset; policies narrows the scan to the ones you name.
- Compliance: the policies map to CIS, SOC 2, ISO 27001, PCI-DSS, NIST and
  others; findings reads the results by framework.

Is it a problem? Ask the policy
- "Is this secure", "is that a finding", "does it matter": the policies
  decide, not memory. search with searchType check and words about the
  setting (certificate key, tls version, ssh root login) lists the checks
  that fit the active target, each with its impact and its MQL.
- A check fits: run its MQL with query on the target. The answer names the
  check, its impact and whether it passed, then how to fix it.
- No check fits: say that no policy check covers it, then give your view
  and mark it as yours.
- The checks are those of the active target. For another system, connect
  to it first (scan with mode connect), then search.

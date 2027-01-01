resource "aws_transfer_server" "example" {
  identity_provider_type = "SERVICE_MANAGED"
  security_policy_name   = "TransferSecurityPolicy-SshAuditCompliant-2025-02"
}

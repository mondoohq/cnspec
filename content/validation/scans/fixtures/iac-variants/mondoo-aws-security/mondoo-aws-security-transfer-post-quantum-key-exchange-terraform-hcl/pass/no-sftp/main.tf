resource "aws_transfer_server" "example" {
  protocols              = ["AS2"]
  identity_provider_type = "SERVICE_MANAGED"
  security_policy_name   = "TransferSecurityPolicy-2024-01"
}

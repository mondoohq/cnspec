resource "aws_transfer_server" "example" {
  region                 = "eu-west-3"
  identity_provider_type = "SERVICE_MANAGED"
  security_policy_name   = "TransferSecurityPolicy-2025-03"
}

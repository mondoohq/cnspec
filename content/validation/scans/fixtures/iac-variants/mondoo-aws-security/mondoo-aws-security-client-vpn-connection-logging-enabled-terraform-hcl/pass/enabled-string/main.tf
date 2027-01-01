resource "aws_ec2_client_vpn_endpoint" "example" {
  server_certificate_arn = "arn:aws:acm:us-east-1:123456789012:certificate/00000000-0000-0000-0000-000000000000"
  client_cidr_block      = "10.100.0.0/22"

  authentication_options {
    type                       = "certificate-authentication"
    root_certificate_chain_arn = "arn:aws:acm:us-east-1:123456789012:certificate/00000000-0000-0000-0000-000000000000"
  }

  connection_log_options {
    enabled              = "true"
    cloudwatch_log_group = "/aws/clientvpn/example"
  }
}

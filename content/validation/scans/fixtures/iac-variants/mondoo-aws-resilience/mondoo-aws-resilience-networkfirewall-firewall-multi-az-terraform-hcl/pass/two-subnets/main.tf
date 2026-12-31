resource "aws_networkfirewall_firewall" "example" {
  name                = "example"
  firewall_policy_arn = "arn:aws:network-firewall:us-east-1:123456789012:firewall-policy/example"
  vpc_id              = "vpc-0123456789abcdef0"

  subnet_mapping {
    subnet_id = "subnet-0123456789abcdef0"
  }

  subnet_mapping {
    subnet_id = "subnet-0fedcba9876543210"
  }
}

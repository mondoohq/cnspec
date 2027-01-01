resource "aws_networkfirewall_firewall" "example" {
  name                = "example"
  firewall_policy_arn = "arn:aws:network-firewall:us-east-1:123456789012:firewall-policy/example"
  transit_gateway_id  = "tgw-0123456789abcdef0"

  availability_zone_mapping {
    availability_zone_id = "use1-az1"
  }

  availability_zone_mapping {
    availability_zone_id = "use1-az2"
  }
}

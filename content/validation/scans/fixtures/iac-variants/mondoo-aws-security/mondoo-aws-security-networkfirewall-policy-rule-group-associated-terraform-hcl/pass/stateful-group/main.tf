resource "aws_networkfirewall_firewall_policy" "perimeter" {
  name = "perimeter"

  firewall_policy {
    stateless_default_actions          = ["aws:forward_to_sfe"]
    stateless_fragment_default_actions = ["aws:forward_to_sfe"]

    stateful_rule_group_reference {
      resource_arn = "arn:aws:network-firewall:us-east-1:123456789012:stateful-rulegroup/perimeter"
    }
  }
}

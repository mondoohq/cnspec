resource "aws_networkfirewall_firewall_policy" "perimeter" {
  name = "perimeter"

  firewall_policy {
    stateless_default_actions          = ["aws:pass"]
    stateless_fragment_default_actions = ["aws:pass"]
  }
}

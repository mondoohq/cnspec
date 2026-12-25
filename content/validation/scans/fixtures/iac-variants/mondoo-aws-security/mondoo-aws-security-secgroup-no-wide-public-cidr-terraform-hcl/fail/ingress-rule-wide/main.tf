# Non-compliant: a /10 public source on a standalone rule.
resource "aws_vpc_security_group_ingress_rule" "fail_example" {
  security_group_id = "sg-0123456789abcdef0"
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "34.192.0.0/10"
}

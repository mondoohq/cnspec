# Compliant: a single address.
resource "aws_vpc_security_group_ingress_rule" "pass_example" {
  security_group_id = "sg-0123456789abcdef0"
  ip_protocol       = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_ipv4         = "198.51.100.7/32"
}

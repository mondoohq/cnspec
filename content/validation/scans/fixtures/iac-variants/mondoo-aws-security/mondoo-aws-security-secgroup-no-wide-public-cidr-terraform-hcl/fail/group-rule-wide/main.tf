# Non-compliant: a /16 public source on a security group rule.
resource "aws_security_group_rule" "fail_example" {
  type              = "ingress"
  security_group_id = "sg-0123456789abcdef0"
  protocol          = "tcp"
  from_port         = 443
  to_port           = 443
  cidr_blocks       = ["54.240.0.0/16"]
}

# Compliant for this check: 0.0.0.0/0 is covered by the open port checks.
resource "aws_security_group" "pass_example" {
  name   = "example"
  vpc_id = "vpc-0123456789abcdef0"

  ingress {
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

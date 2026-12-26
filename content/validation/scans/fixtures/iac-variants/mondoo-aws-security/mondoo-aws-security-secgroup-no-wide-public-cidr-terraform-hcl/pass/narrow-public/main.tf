# Compliant: a /24 public source.
resource "aws_security_group" "pass_example" {
  name   = "example"
  vpc_id = "vpc-0123456789abcdef0"

  ingress {
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["203.0.113.0/24"]
  }
}

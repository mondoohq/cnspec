# Non-compliant: a /8 public source.
resource "aws_security_group" "fail_example" {
  name   = "example"
  vpc_id = "vpc-0123456789abcdef0"

  ingress {
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["52.0.0.0/8"]
  }
}

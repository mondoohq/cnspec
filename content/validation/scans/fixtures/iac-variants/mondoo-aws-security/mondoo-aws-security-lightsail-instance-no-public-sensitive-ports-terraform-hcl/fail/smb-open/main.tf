# Non-compliant: SMB on 445 open to the internet.
resource "aws_lightsail_instance_public_ports" "fail_example" {
  instance_name = "example"

  port_info {
    protocol  = "tcp"
    from_port = 445
    to_port   = 445
    cidrs     = ["0.0.0.0/0"]
  }
}

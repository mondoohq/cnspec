# Non-compliant: Kafka on 9092 open to the internet.
resource "aws_lightsail_instance_public_ports" "fail_example" {
  instance_name = "example"

  port_info {
    protocol  = "tcp"
    from_port = 9092
    to_port   = 9092
    cidrs     = ["0.0.0.0/0"]
  }
}

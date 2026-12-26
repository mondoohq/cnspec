# Compliant: Kafka on 9092 limited to one range.
resource "aws_lightsail_instance_public_ports" "pass_example" {
  instance_name = "example"

  port_info {
    protocol  = "tcp"
    from_port = 9092
    to_port   = 9092
    cidrs     = ["203.0.113.0/24"]
  }
}

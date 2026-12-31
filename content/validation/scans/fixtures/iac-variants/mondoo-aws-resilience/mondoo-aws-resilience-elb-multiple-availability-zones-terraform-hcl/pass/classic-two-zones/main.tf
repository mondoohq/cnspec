resource "aws_elb" "example" {
  name                = "example"
  availability_zones = ["us-east-1a", "us-east-1b"]

  listener {
    lb_port           = 80
    lb_protocol       = "http"
    instance_port     = 80
    instance_protocol = "http"
  }
}

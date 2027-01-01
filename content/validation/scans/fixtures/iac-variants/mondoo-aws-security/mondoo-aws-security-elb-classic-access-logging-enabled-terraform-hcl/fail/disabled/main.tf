resource "aws_elb" "example" {
  name    = "example"
  subnets = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]

  listener {
    lb_port           = 80
    lb_protocol       = "http"
    instance_port     = 80
    instance_protocol = "http"
  }

  access_logs {
    bucket = "example-elb-logs"
    enabled = false
  }
}

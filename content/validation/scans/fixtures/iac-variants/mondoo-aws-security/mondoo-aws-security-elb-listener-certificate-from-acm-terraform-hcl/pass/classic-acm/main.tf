resource "aws_elb" "example" {
  name    = "example"
  subnets = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]

  listener {
    lb_port            = 443
    lb_protocol        = "https"
    instance_port      = 80
    instance_protocol  = "http"
    ssl_certificate_id = "arn:aws:acm:us-east-1:123456789012:certificate/00000000-0000-0000-0000-000000000000"
  }
}

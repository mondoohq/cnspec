resource "aws_lb" "example" {
  name               = "example"
  load_balancer_type = "network"
  internal           = true
  subnets = ["subnet-0123456789abcdef0"]
}

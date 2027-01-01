resource "aws_lb" "example" {
  name               = "example"
  load_balancer_type = "gateway"
  internal           = true
  subnets            = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]
  enable_cross_zone_load_balancing = false
}

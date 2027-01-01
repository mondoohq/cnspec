resource "aws_lb" "example" {
  name               = "example"
  load_balancer_type = "network"
  internal           = true

  subnet_mapping {
    subnet_id = "subnet-0123456789abcdef0"
  }

  subnet_mapping {
    subnet_id = "subnet-0fedcba9876543210"
  }
}

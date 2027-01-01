resource "aws_autoscaling_group" "example" {
  name                = "example"
  min_size            = 1
  max_size            = 1
  vpc_zone_identifier = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]

  launch_template {
    id      = "lt-0123456789abcdef0"
    version = "$Latest"
  }
}

resource "aws_lb_target_group" "example" {
  name     = "example"
  port     = 443
  protocol = "HTTPS"
  vpc_id   = "vpc-0123456789abcdef0"
}

resource "aws_autoscaling_group" "example" {
  name                      = "example"
  min_size                  = 2
  max_size                  = 4
  vpc_zone_identifier       = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]
  target_group_arns         = [aws_lb_target_group.example.arn]
  health_check_type         = "EC2"
  health_check_grace_period = 300

  launch_template {
    id      = "lt-0123456789abcdef0"
    version = "$Latest"
  }
}

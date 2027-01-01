variable "subnet_ids" {
  type = list(string)
}

resource "aws_autoscaling_group" "example" {
  name                = "example"
  min_size            = 2
  max_size            = 4
  vpc_zone_identifier = var.subnet_ids

  launch_template {
    id      = "lt-0123456789abcdef0"
    version = "$Latest"
  }
}

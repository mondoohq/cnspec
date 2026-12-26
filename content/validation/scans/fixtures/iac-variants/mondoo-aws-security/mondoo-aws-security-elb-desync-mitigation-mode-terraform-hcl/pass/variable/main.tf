variable "desync_mode" {
  type    = string
  default = "defensive"
}

resource "aws_lb" "web" {
  name                   = "web"
  load_balancer_type     = "application"
  subnets                = [aws_subnet.a.id, aws_subnet.b.id]
  security_groups        = [aws_security_group.web.id]
  desync_mitigation_mode = var.desync_mode
}

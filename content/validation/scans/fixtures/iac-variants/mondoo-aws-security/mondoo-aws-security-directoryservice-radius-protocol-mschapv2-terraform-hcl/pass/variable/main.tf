variable "radius_shared_secret" {
  type      = string
  sensitive = true
}

resource "aws_directory_service_radius_settings" "mfa" {
  directory_id            = aws_directory_service_directory.corp.id
  authentication_protocol = var.radius_protocol
  display_label           = "MFA"
  radius_port             = 1812
  radius_retries          = 3
  radius_servers          = ["10.0.1.5"]
  radius_timeout          = 5
  shared_secret           = var.radius_shared_secret
}

variable "radius_protocol" {
  type    = string
  default = "MS-CHAPv2"
}

resource "aws_lightsail_instance" "example" {
  name              = "example"
  availability_zone = "us-east-1a"
  blueprint_id      = "amazon_linux_2023"
  bundle_id         = "small_3_0"

  add_on {
    type          = "AutoSnapshot"
    snapshot_time = "03:00"
    status        = "Disabled"
  }
}

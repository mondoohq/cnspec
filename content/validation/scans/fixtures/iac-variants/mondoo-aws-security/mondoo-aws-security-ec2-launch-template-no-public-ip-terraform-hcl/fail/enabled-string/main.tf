resource "aws_launch_template" "example" {
  name          = "example"
  image_id      = "ami-0123456789abcdef0"
  instance_type = "t3.micro"

  network_interfaces {
    device_index                = 0
    subnet_id                   = "subnet-0123456789abcdef0"
    associate_public_ip_address = "true"
  }
}

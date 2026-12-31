resource "aws_launch_template" "example" {
  name          = "example"
  image_id      = "ami-0123456789abcdef0"
  instance_type = "t3.micro"
}

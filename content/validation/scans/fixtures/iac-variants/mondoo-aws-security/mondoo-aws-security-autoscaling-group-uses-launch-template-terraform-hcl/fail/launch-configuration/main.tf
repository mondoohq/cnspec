resource "aws_launch_configuration" "example" {
  name_prefix   = "example-"
  image_id      = "ami-0123456789abcdef0"
  instance_type = "t3.micro"
}

resource "aws_autoscaling_group" "example" {
  name                = "example"
  min_size            = 2
  max_size            = 4
  vpc_zone_identifier = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]
  launch_configuration = aws_launch_configuration.example.name
}

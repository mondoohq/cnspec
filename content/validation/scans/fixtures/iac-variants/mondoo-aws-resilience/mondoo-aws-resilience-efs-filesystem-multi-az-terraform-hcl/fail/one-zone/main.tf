resource "aws_efs_file_system" "example" {
  creation_token         = "example"
  encrypted              = true
  availability_zone_name = "us-east-1a"
}

resource "aws_efs_mount_target" "zone_a" {
  file_system_id = aws_efs_file_system.example.id
  subnet_id      = "subnet-0123456789abcdef0"
}

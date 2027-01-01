resource "aws_efs_file_system" "example" {
  creation_token         = "example"
  encrypted              = true
}

resource "aws_efs_mount_target" "zone_a" {
  file_system_id = aws_efs_file_system.example.id
  subnet_id      = "subnet-0123456789abcdef0"
}

resource "aws_efs_mount_target" "zone_b" {
  file_system_id = aws_efs_file_system.example.id
  subnet_id      = "subnet-0fedcba9876543210"
}

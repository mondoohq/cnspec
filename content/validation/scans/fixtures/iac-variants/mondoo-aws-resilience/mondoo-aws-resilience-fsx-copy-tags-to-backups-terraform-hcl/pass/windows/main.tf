resource "aws_fsx_windows_file_system" "shares" {
  active_directory_id  = aws_directory_service_directory.example.id
  storage_capacity     = 300
  throughput_capacity  = 32
  deployment_type      = "MULTI_AZ_1"
  subnet_ids           = [aws_subnet.a.id, aws_subnet.b.id]
  preferred_subnet_id  = aws_subnet.a.id
  copy_tags_to_backups = true
}

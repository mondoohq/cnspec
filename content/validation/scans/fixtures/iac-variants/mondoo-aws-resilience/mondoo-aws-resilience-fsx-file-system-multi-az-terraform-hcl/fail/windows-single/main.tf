resource "aws_fsx_windows_file_system" "shares" {
  active_directory_id = aws_directory_service_directory.example.id
  storage_capacity    = 300
  throughput_capacity = 32
  deployment_type     = "SINGLE_AZ_2"
  subnet_ids          = [aws_subnet.a.id]
}

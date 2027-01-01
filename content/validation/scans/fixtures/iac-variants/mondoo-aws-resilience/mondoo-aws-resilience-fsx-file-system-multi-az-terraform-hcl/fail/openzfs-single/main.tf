resource "aws_fsx_openzfs_file_system" "home" {
  deployment_type     = "SINGLE_AZ_1"
  storage_capacity    = 64
  throughput_capacity = 160
  subnet_ids          = [aws_subnet.a.id]
}

resource "aws_fsx_openzfs_file_system" "home" {
  deployment_type      = "MULTI_AZ_1"
  storage_capacity     = 64
  throughput_capacity  = 160
  subnet_ids           = [aws_subnet.a.id, aws_subnet.b.id]
  preferred_subnet_id  = aws_subnet.a.id
  copy_tags_to_backups = false
  copy_tags_to_volumes = true
}

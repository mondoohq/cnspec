resource "aws_fsx_lustre_file_system" "scratch" {
  deployment_type             = "PERSISTENT_1"
  storage_capacity            = 1200
  per_unit_storage_throughput = 50
  subnet_ids                  = [aws_subnet.a.id]
  copy_tags_to_backups        = true
}

resource "aws_dms_replication_instance" "example" {
  replication_instance_id    = "example"
  replication_instance_class = "dms.t3.medium"
  allocated_storage          = 50
  publicly_accessible        = false
  auto_minor_version_upgrade = false
}

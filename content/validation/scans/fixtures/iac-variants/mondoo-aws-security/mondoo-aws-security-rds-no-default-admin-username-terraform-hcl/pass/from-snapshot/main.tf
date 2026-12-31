resource "aws_db_instance" "example" {
  identifier          = "example"
  instance_class      = "db.t4g.medium"
  snapshot_identifier = "example-snapshot"
  storage_encrypted   = true
  skip_final_snapshot = true
}

resource "aws_db_instance" "replica" {
  identifier          = "example-replica"
  instance_class      = "db.t4g.medium"
  replicate_source_db = aws_db_instance.example.identifier
  skip_final_snapshot = true
}

resource "aws_rds_cluster" "example" {
  cluster_identifier  = "example"
  engine              = "aurora-postgresql"
  snapshot_identifier = "example-cluster-snapshot"
  skip_final_snapshot = true
}

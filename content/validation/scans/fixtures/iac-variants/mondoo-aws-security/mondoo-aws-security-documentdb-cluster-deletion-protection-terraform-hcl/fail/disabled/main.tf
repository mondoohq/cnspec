variable "master_password" {
  type      = string
  sensitive = true
}

resource "aws_docdb_cluster" "example" {
  cluster_identifier  = "example-cluster"
  engine              = "docdb"
  master_username     = "docdbadmin"
  master_password     = var.master_password
  storage_encrypted   = true
  deletion_protection = false
}

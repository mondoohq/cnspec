resource "aws_redshift_cluster" "example" {
  cluster_identifier     = "example"
  database_name          = "sales"
  master_username        = "dwowner"
  manage_master_password = true
  node_type              = "ra3.xlplus"
  number_of_nodes        = 2
  encrypted              = true
  publicly_accessible    = false
  allow_version_upgrade  = false
  skip_final_snapshot    = true
}

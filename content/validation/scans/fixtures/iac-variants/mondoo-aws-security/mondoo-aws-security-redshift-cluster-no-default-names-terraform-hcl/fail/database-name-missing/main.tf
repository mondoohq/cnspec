resource "aws_redshift_cluster" "example" {
  cluster_identifier     = "example"
  master_username        = "dwowner"
  manage_master_password = true
  node_type              = "ra3.xlplus"
  number_of_nodes        = 2
  encrypted              = true
  publicly_accessible    = false
  skip_final_snapshot    = true
}

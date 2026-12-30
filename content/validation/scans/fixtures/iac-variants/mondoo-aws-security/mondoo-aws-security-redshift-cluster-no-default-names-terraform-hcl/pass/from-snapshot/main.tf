resource "aws_redshift_cluster" "example" {
  cluster_identifier  = "example"
  node_type           = "ra3.xlplus"
  number_of_nodes     = 2
  snapshot_identifier = "example-snapshot"
  encrypted           = true
  publicly_accessible = false
  skip_final_snapshot = true
}

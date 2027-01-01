resource "aws_neptune_cluster" "example" {
  cluster_identifier                  = "example"
  storage_encrypted                   = true
  iam_database_authentication_enabled = true
  copy_tags_to_snapshot               = false
  skip_final_snapshot                 = true
}

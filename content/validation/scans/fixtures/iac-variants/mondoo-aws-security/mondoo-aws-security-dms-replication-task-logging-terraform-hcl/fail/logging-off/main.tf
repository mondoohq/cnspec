resource "aws_dms_replication_task" "example" {
  replication_task_id       = "orders"
  migration_type            = "full-load-and-cdc"
  replication_instance_arn  = aws_dms_replication_instance.example.replication_instance_arn
  source_endpoint_arn       = aws_dms_endpoint.source.endpoint_arn
  target_endpoint_arn       = aws_dms_endpoint.target.endpoint_arn
  table_mappings            = file("table-mappings.json")
  replication_task_settings = jsonencode({
    Logging = {
      EnableLogging = false
    }
  })
}

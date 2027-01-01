resource "aws_dms_replication_task" "example" {
  replication_task_id       = "orders"
  migration_type            = "full-load-and-cdc"
  replication_instance_arn  = aws_dms_replication_instance.example.replication_instance_arn
  source_endpoint_arn       = aws_dms_endpoint.source.endpoint_arn
  target_endpoint_arn       = aws_dms_endpoint.target.endpoint_arn
  table_mappings            = file("table-mappings.json")
  replication_task_settings = <<-EOT
    {
      "Logging": {
        "EnableLogging": true,
        "LogComponents": [
          {
            "Id": "SOURCE_CAPTURE",
            "Severity": "LOGGER_SEVERITY_DEFAULT"
          },
          {
            "Id": "SOURCE_UNLOAD",
            "Severity": "LOGGER_SEVERITY_DEFAULT"
          },
          {
            "Id": "TARGET_APPLY",
            "Severity": "LOGGER_SEVERITY_ERROR"
          },
          {
            "Id": "TARGET_LOAD",
            "Severity": "LOGGER_SEVERITY_DEFAULT"
          }
        ]
      }
    }
  EOT
}

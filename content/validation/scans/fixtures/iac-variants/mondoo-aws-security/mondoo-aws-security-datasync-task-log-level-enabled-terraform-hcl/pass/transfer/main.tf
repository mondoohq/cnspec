resource "aws_datasync_task" "example" {
  name                     = "example"
  source_location_arn      = "arn:aws:datasync:us-east-1:111122223333:location/loc-0123456789abcdef0"
  destination_location_arn = "arn:aws:datasync:us-east-1:111122223333:location/loc-0fedcba9876543210"
  cloudwatch_log_group_arn = "arn:aws:logs:us-east-1:111122223333:log-group:/aws/datasync/example"

  options {
    log_level = "TRANSFER"
  }
}
